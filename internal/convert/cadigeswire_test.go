package convert

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func TestIGESLineBuffer(t *testing.T) {
	for _, tc := range []struct {
		name, format string
		v            cadVerdict
		data         []float32
		ok           bool
	}{
		{"segments", "iges", cadVerdict{Segments: 2}, []float32{-1, 0, 4, 2, 3, 5, 2, 3, 5, 7, -2, 9}, true},
		{"short", "iges", cadVerdict{Segments: 1}, []float32{1, 2, 3}, false},
		{"long", "iges", cadVerdict{Segments: 1}, make([]float32, 9), false},
		{"nonfinite", "iges", cadVerdict{Segments: 1}, []float32{0, 1, 2, 3, 4, float32(math.Inf(1))}, false},
		{"mixed", "iges", cadVerdict{Segments: 1, Triangles: 1}, make([]float32, 6), false},
		{"wrong source", "step", cadVerdict{Segments: 1}, make([]float32, 6), false},
		{"limit", "iges", cadVerdict{Segments: 262145}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mesh, err := newRenderMesh(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer mesh.Close()
			if err := binary.Write(mesh, binary.LittleEndian, tc.data); err != nil {
				t.Fatal(err)
			}
			box, err := validatePreviewGeometry(mesh, tc.v, tc.format, CADOpts{})
			if tc.ok {
				if err != nil || box.Min != [3]float64{-1, -2, 4} || box.Max != [3]float64{7, 3, 9} {
					t.Fatalf("box %+v, %v", box, err)
				}
			} else if !errors.Is(err, ErrCADEmptyResult) {
				t.Fatalf("accepted invalid segment plane: %v", err)
			}
		})
	}
}
