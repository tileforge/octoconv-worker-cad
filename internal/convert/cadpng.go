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
// better as unfiltered RGB. Level 8 avoids the long match search at level 9.
// Leave alpha conversion and other pixel formats to image/png.
func cadEncodeDimensions(img image.Image) ([]byte, error) {
	var encoded bytes.Buffer
	rgba, ok := img.(*image.RGBA)
	if !ok || !rgba.Opaque() {
		err := png.Encode(&encoded, img)
		return encoded.Bytes(), err
	}

	var data bytes.Buffer
	zw, err := zlib.NewWriterLevel(&data, 8)
	if err != nil {
		return nil, err
	}
	w, h := rgba.Rect.Dx(), rgba.Rect.Dy()
	row := make([]byte, 1+3*w) // The first byte is PNG filter 0 on every row.
	for y := range h {
		src := rgba.Pix[y*rgba.Stride:][:4*w]
		for x := range w {
			i, j := 4*x, 1+3*x
			row[j], row[j+1], row[j+2] = src[i], src[i+1], src[i+2]
		}
		if _, err := zw.Write(row); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}

	var header [13]byte
	binary.BigEndian.PutUint32(header[:4], uint32(w))
	binary.BigEndian.PutUint32(header[4:8], uint32(h))
	header[8], header[9] = 8, 2 // 8 bits per channel, truecolor.
	encoded.Grow(8 + len(header) + data.Len() + 3*12)
	encoded.WriteString("\x89PNG\r\n\x1a\n")
	cadPNGChunk(&encoded, "IHDR", header[:])
	cadPNGChunk(&encoded, "IDAT", data.Bytes())
	cadPNGChunk(&encoded, "IEND", nil)
	return encoded.Bytes(), nil
}

func cadPNGChunk(out *bytes.Buffer, name string, payload []byte) {
	out.Write(binary.BigEndian.AppendUint32(nil, uint32(len(payload))))
	start := out.Len()
	out.WriteString(name)
	out.Write(payload)
	sum := crc32.ChecksumIEEE(out.Bytes()[start:])
	out.Write(binary.BigEndian.AppendUint32(nil, sum))
}
