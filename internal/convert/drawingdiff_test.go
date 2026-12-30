package convert

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func TestDrawingAlignment(t *testing.T) {
	t.Parallel()
	sheet := func(offset int) *image.Gray {
		img := image.NewGray(image.Rect(0, 0, 90, 70))
		draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
		draw.Draw(img, image.Rect(10+offset, 20, 18+offset, 37), image.Black, image.Point{}, draw.Src)
		return img
	}
	compare := func(a, b *image.Gray, align bool) drawingReport {
		t.Helper()
		out, err := compareSheets(a, b, drawingReport{Align: align})
		if err != nil {
			t.Fatal(err)
		}
		var r drawingReport
		if err = json.Unmarshal(out[1], &r); err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{0, 2} {
			img, err := png.Decode(bytes.NewReader(out[i]))
			if err != nil || img.Bounds().Dx() != map[int]int{0: 90, 2: 180}[i] || img.Bounds().Dy() != 70 {
				t.Fatal("image", i, err)
			}
		}
		return r
	}
	a, b := sheet(0), sheet(15)
	if r := compare(a, b, false); !r.Changed || r.Added != 136 || r.Removed != 136 || r.DX != 0 {
		t.Fatal(r)
	}
	if r := compare(a, b, true); r.Changed || r.DX != -15 || r.DY != 0 || r.Common != 136 {
		t.Fatal(r)
	}
	b.SetGray(70, 50, color.Gray{})
	if r := compare(a, b, true); !r.Changed || r.Added != 1 || r.Removed != 0 {
		t.Fatal(r)
	}
	b.SetGray(1, 1, color.Gray{})
	if r := compare(a, b, true); r.DX != 0 || r.DY != 0 {
		t.Fatal("clipped ink", r)
	}
	if r := compare(a, a, false); r.Changed {
		t.Fatal(r)
	}
}

func TestPDFSheetLength(t *testing.T) {
	t.Parallel()
	raw := []byte("Encrypted:       no\nPage    2 size:  800 x 595.12 pts (A4)\n")
	if n, err := pdfPageLength(raw, 2); err != nil || n != 800 {
		t.Fatal(n, err)
	}
	if _, err := pdfPageLength(raw, 3); err == nil {
		t.Fatal("wrong page")
	}
	if _, err := pdfPageLength([]byte("Page    1 size:  600 x 500 pts"), 1); err == nil {
		t.Fatal("no encryption status")
	}
}
