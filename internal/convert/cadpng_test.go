package convert

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

func TestDimensionPNGPreservesGradientAndLabels(t *testing.T) {
	const size = 512
	src := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 160; y < 352; y++ {
		for x := 32; x < 480; x++ {
			shade := uint8(80 + (x-32)/3)
			src.SetRGBA(x, y, color.RGBA{R: shade, G: shade + 4, B: shade + 7, A: 255})
		}
	}
	bounds := stlBounds{Max: [3]float64{64, 128, 40}}
	doc := measurements.Document{BBox: measurements.BBox{Min: bounds.Min[:], Max: bounds.Max[:]}, Unit: measurements.UnitMM}
	for _, background := range []string{CADBackgroundOpq, CADBackgroundTr} {
		t.Run(background, func(t *testing.T) {
			opts := CADOpts{Size: new(size), Background: background, View: CADViewIso}
			annotated, err := cadDimensionImage(src, bounds, doc, opts, 1)
			if err != nil {
				t.Fatal(err)
			}
			got, err := cadEncodeDimensions(annotated)
			if err != nil {
				t.Fatal(err)
			}
			var control bytes.Buffer
			uncompressed := png.Encoder{CompressionLevel: png.NoCompression}
			if err := uncompressed.Encode(&control, annotated); err != nil {
				t.Fatal(err)
			}
			want, err := png.Decode(&control)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := png.Decode(bytes.NewReader(got))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded, want) {
				t.Fatal("annotated PNG differs from uncompressed control")
			}
			if background == CADBackgroundOpq {
				var previous bytes.Buffer
				if err := png.Encode(&previous, annotated); err != nil {
					t.Fatal(err)
				}
				if len(got) >= previous.Len() {
					t.Fatalf("annotated PNG is %d bytes, want fewer than default %d", len(got), previous.Len())
				}
			}
		})
	}
}
