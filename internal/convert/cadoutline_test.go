package convert

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func TestCADMatchesOutline(t *testing.T) {
	const size = 512
	type point = [3]float32
	a, b, c, d := point{0, -1, 0}, point{1, 0, 0}, point{0, 1, 0}, point{-1, 0, 0}
	lines := [][2]point{{a, b}, {b, c}, {c, d}, {d, a}}
	projection := cadProjection{{.375, 0, 0, .5}, {0, .375, 0, .5}}
	box := stlBounds{Min: [3]float64{-1, -1, 0}, Max: [3]float64{1, 1, 0}}
	matches := func(img image.Image, bg string, lines [][2]point, p cadProjection) bool {
		var data bytes.Buffer
		if err := binary.Write(&data, binary.LittleEndian, lines); err != nil {
			t.Fatal(err)
		}
		facts, _ := judgeSurfaceFrame(t, img, bg)
		return facts.matchesOutline(img, bg, size, bytes.NewReader(data.Bytes()), len(lines), box, p)
	}
	newFrame := func(bg string) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		if bg == CADBackgroundOpq {
			draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		}
		for k := 0; k <= 192; k++ {
			for _, pt := range []image.Point{{256 + k, 64 + k}, {256 + k, 448 - k}, {256 - k, 64 + k}, {256 - k, 448 - k}} {
				img.Set(pt.X, pt.Y, color.Black)
			}
		}
		return img
	}
	for _, bg := range []string{CADBackgroundOpq, CADBackgroundTr} {
		img := newFrame(bg)
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		if _, err := JudgeCADPNG(&data, size, bg); !errors.Is(err, ErrCADRenderRejected) {
			t.Fatalf("surface-only gate changed: %v", err)
		}
		if !matches(img, bg, lines, projection) {
			t.Fatalf("lost %s outline", bg)
		}
		if matches(img, bg, lines[:3], projection) {
			t.Fatal("open contour accepted")
		}
		broken := append([][2]point(nil), lines...)
		broken[2][0][2] = .1
		if matches(img, bg, broken, projection) {
			t.Fatal("hidden gap accepted")
		}
		shifted := projection
		shifted[0][3] += .05
		if matches(img, bg, lines, shifted) {
			t.Fatal("wrong camera accepted")
		}
		img.Set(256, 256, color.Black)
		if matches(img, bg, lines, projection) {
			t.Fatal("extra ink accepted")
		}
		img = newFrame(bg)
		for k := 200; k <= 230; k++ {
			img.Set(k, 320-k, img.At(0, 0))
		}
		if matches(img, bg, lines, projection) {
			t.Fatal("missing ink accepted")
		}
	}
	if matches(newFrame(CADBackgroundOpq), CADBackgroundTr, lines, projection) ||
		matches(newFrame(CADBackgroundTr), CADBackgroundOpq, lines, projection) {
		t.Fatal("wrong background accepted")
	}
}
