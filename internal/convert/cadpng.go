package convert

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
)

// Repeated colors in the background, lettering and shaded faces compress
// well without PNG row filters.
func cadEncodeDimensions(img image.Image) ([]byte, error) {
	var encoded bytes.Buffer
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba.Rect.Empty() {
		err := png.Encode(&encoded, img)
		return encoded.Bytes(), err
	}

	w, h := rgba.Rect.Dx(), rgba.Rect.Dy()
	channels, colorType := 3, byte(2) // PNG truecolor
	if !rgba.Opaque() {
		channels, colorType = 4, 6 // PNG truecolor with alpha
	}
	// Level 9 spends most of its time searching long match chains in flat
	// backgrounds and labels. Level 8 keeps the same lossless row layout.
	const level = 8
	var data bytes.Buffer
	zw, err := zlib.NewWriterLevel(&data, level)
	if err != nil {
		return nil, err
	}
	row := make([]byte, 1+channels*w) // The first byte is PNG filter 0 on every row.
	for y := range h {
		src := rgba.Pix[y*rgba.Stride:][:4*w]
		if channels == 4 {
			cadPNGAlphaRow(row[1:], src)
		} else {
			for x := range w {
				i, j := 4*x, 1+3*x
				row[j], row[j+1], row[j+2] = src[i], src[i+1], src[i+2]
			}
		}
		if _, err := zw.Write(row); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}

	var header [13]byte
	size := 8 + len(header) + data.Len() + 3*12
	// Smooth gradients can compress much better with PNG's adaptive filters.
	// Skip a second encode when the unfiltered file fits in one bit per pixel.
	if size > w*h/8 {
		var filtered bytes.Buffer
		if err := png.Encode(&filtered, img); err != nil {
			return nil, err
		}
		if filtered.Len() < size {
			return filtered.Bytes(), nil
		}
	}
	binary.BigEndian.PutUint32(header[:4], uint32(w))
	binary.BigEndian.PutUint32(header[4:8], uint32(h))
	header[8], header[9] = 8, colorType
	encoded.Grow(size)
	encoded.WriteString("\x89PNG\r\n\x1a\n")
	cadPNGChunk(&encoded, "IHDR", header[:])
	cadPNGChunk(&encoded, "IDAT", data.Bytes())
	cadPNGChunk(&encoded, "IEND", nil)
	return encoded.Bytes(), nil
}

// image.RGBA stores premultiplied colors. Convert to straight alpha with
// the same 16-bit intermediate and truncation as image/png.
func cadPNGAlphaRow(dst, src []byte) {
	copy(dst, src)
	for i := 0; i < len(dst); i += 4 {
		a := uint32(dst[i+3])
		switch a {
		case 255:
			continue
		case 0:
			clear(dst[i : i+3])
		default:
			for j := i; j < i+3; j++ {
				dst[j] = uint8((uint32(dst[j]) * 0xffff / a) >> 8)
			}
		}
	}
}

func cadPNGChunk(out *bytes.Buffer, name string, payload []byte) {
	out.Write(binary.BigEndian.AppendUint32(nil, uint32(len(payload))))
	start := out.Len()
	out.WriteString(name)
	out.Write(payload)
	sum := crc32.ChecksumIEEE(out.Bytes()[start:])
	out.Write(binary.BigEndian.AppendUint32(nil, sum))
}
