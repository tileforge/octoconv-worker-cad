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
			annotated, err := cadDimensionImage(src, bounds, doc, opts, 1, testProjection(bounds, opts.View))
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
			var filtered bytes.Buffer
			if err := png.Encode(&filtered, annotated); err != nil {
				t.Fatal(err)
			}
			if len(got) >= filtered.Len() {
				t.Fatalf("annotated PNG is %d bytes, want fewer than filtered %d", len(got), filtered.Len())
			}
		})
	}
}

func TestDimensionPNGCompressesSmoothColorGradients(t *testing.T) {
	const size = 256
	src := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8((x + y) / 2), A: 255})
		}
	}
	got, err := cadEncodeDimensions(src)
	if err != nil {
		t.Fatal(err)
	}
	var filtered bytes.Buffer
	if err := png.Encode(&filtered, src); err != nil {
		t.Fatal(err)
	}
	if len(got) > filtered.Len() {
		t.Fatalf("gradient PNG is %d bytes, want at most %d", len(got), filtered.Len())
	}
	decoded, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, src) {
		t.Fatal("gradient pixels changed")
	}
}

func TestDimensionPNGPreservesAlphaAtMaximumSize(t *testing.T) {
	const size = CADMaxRenderSize
	// Use a cropped frame to exercise the stride on the last row.
	src := image.NewRGBA(image.Rect(0, 0, size+1, size+1))
	for a := range 256 {
		src.SetRGBA(a+1, size, color.RGBA{R: uint8(a), G: uint8(a / 2), B: uint8(a / 3), A: uint8(a)})
	}
	frame := src.SubImage(image.Rect(1, 1, size+1, size+1))
	got, err := cadEncodeDimensions(frame)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	for a := range 256 {
		want := color.NRGBAModel.Convert(src.At(a+1, size))
		if c := decoded.At(a, size-1); c != want {
			t.Fatalf("alpha %d: decoded %v, want %v", a, c, want)
		}
	}
}

func BenchmarkCADEncodeDimensions(b *testing.B) {
	const size = CADDefaultRenderSize
	src := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 260; y < 1020; y++ {
		for x := 80; x < 1200; x++ {
			shade := uint8(80 + (x-80)/8)
			src.SetRGBA(x, y, color.RGBA{R: shade, G: shade + 4, B: shade + 7, A: 255})
		}
	}
	bounds := stlBounds{Max: [3]float64{64, 128, 40}}
	doc := measurements.Document{BBox: measurements.BBox{Min: bounds.Min[:], Max: bounds.Max[:]}, Unit: measurements.UnitMM}
	opts := CADOpts{Size: new(size), Background: CADBackgroundOpq, View: CADViewIso}
	frame, err := cadDimensionImage(src, bounds, doc, opts, 1, testProjection(bounds, opts.View))
	if err != nil {
		b.Fatal(err)
	}
	var encoded []byte
	b.ReportAllocs()
	for b.Loop() {
		encoded, err = cadEncodeDimensions(frame)
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(encoded)), "bytes/PNG")
}
