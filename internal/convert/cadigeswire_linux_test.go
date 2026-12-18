//go:build cadintegration

package convert

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

func TestIGESCurves(t *testing.T) {
	root := os.Getenv("CAD_IGES_CASES")
	if root == "" {
		t.Skip("set CAD_IGES_CASES to the pinned corpus directory")
	}
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil || len(helper) == 0 {
		t.Fatalf("sandbox unavailable: %v", err)
	}
	c := CADRenderConverter{CADConverter{}.WithSandbox(helper)}
	for _, tc := range []struct {
		file string
		opts map[string]any
		want error
	}{
		{"292.iges", nil, nil},
		{"292.iges", map[string]any{"render_mode": "realistic", "background": "transparent"}, nil},
		{"264.iges", map[string]any{"size": 256}, nil},
		{"264.iges", nil, nil},
		{"264.iges", map[string]any{"background": "transparent", "render_mode": "realistic", "dimensions": false}, nil},
		{"257.iges", nil, ErrCADEmptyResult},
	} {
		t.Run(tc.file, func(t *testing.T) {
			dir := t.TempDir()
			in, out := filepath.Join(dir, tc.file), filepath.Join(dir, "view.png")
			data, err := os.ReadFile(filepath.Join(root, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(in, data, 0600); err != nil {
				t.Fatal(err)
			}
			err = c.Convert(t.Context(), in, out, tc.opts)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				if _, err := os.Stat(CADMeasurementsPath(out)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unexpected measurements")
				}
				return
			}
			raw, err := os.ReadFile(CADMeasurementsPath(out))
			if err != nil {
				t.Fatal(err)
			}
			doc, err := measurements.Validate(raw)
			if err != nil || doc.Solids == nil || *doc.Solids != 0 || doc.Volume != nil || doc.Area != nil || doc.VolumeNullReason != "no_solids" {
				t.Fatalf("wire measures: %s %v", raw, err)
			}
			if tc.file == "264.iges" && (doc.BBox.Min[2] != 0 || doc.BBox.Max[2] != 0 || doc.BilletVolume != nil) {
				t.Fatalf("flat contour gained thickness: %s", raw)
			}
			d, err := parseCADMeasureDraft(filepath.Join(dir, cadMeasureDraftName))
			if err != nil || d.Segments < 1 || d.Triangles != 0 {
				t.Fatalf("unexpected primitives: %+v %v", d, err)
			}
		})
	}
}
