package convert

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func TestPreviewMeshValidation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		triangles int
		length    int
		nonfinite bool
		want      error
	}{
		{"complete", 1, 36, false, nil},
		{"empty", 0, 0, false, ErrCADEmptyResult},
		{"short", 1, 35, false, ErrCADEmptyResult},
		{"extra", 1, 72, false, ErrCADEmptyResult},
		{"nonfinite", 1, 36, true, ErrCADEmptyResult},
		{"too many", CADMaxRenderTriangles + 1, 36, false, ErrCADTooComplex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mesh, err := newRenderMesh(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer mesh.Close()
			data := make([]byte, tc.length)
			if len(data) >= 36 {
				binary.LittleEndian.PutUint32(data[0:], math.Float32bits(-2))
				binary.LittleEndian.PutUint32(data[16:], math.Float32bits(3))
				binary.LittleEndian.PutUint32(data[32:], math.Float32bits(7))
			}
			if tc.nonfinite {
				binary.LittleEndian.PutUint32(data[12:], math.Float32bits(float32(math.NaN())))
			}
			if _, err := mesh.Write(data); err != nil {
				t.Fatal(err)
			}
			bounds, err := validateRenderMesh(mesh, tc.triangles, false)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if err == nil && (bounds.Min != [3]float64{-2, 0, 0} || bounds.Max != [3]float64{0, 3, 7}) {
				t.Fatalf("bounds %+v", bounds)
			}
		})
	}
}

func TestCADSourceColorPlane(t *testing.T) {
	for _, size := range []int{36, 39, 40, 41} {
		f, err := newRenderMesh(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(int64(size)); err != nil {
			t.Fatal(err)
		}
		_, err = validateRenderMesh(f, 1, true)
		f.Close()
		if (size == 40) != (err == nil) {
			t.Fatalf("%d bytes, got %v", size, err)
		}
	}
}
