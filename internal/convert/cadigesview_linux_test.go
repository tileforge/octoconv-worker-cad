//go:build cadintegration

package convert

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

func TestIGESViewRecovery(t *testing.T) {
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
		file     string
		opts     map[string]any
		rejected bool
	}{
		{"276.iges", nil, false}, {"276.iges", map[string]any{"view": "auto", "size": 256}, false},
		{"276.iges", map[string]any{"view": "iso"}, true},
		{"282.iges", map[string]any{"background": "transparent"}, false},
		{"286.iges", map[string]any{"render_mode": "realistic", "dimensions": false}, false},
		{"293.iges", nil, true}, {"293.iges", map[string]any{"view": "front"}, false},
	} {
		t.Run(tc.file, func(t *testing.T) {
			dir := t.TempDir()
			src, dst := filepath.Join(dir, tc.file), filepath.Join(dir, "out.png")
			data, err := os.ReadFile(filepath.Join(root, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(src, data, 0600); err != nil {
				t.Fatal(err)
			}
			err = c.Convert(t.Context(), src, dst, tc.opts)
			if tc.rejected {
				if !errors.Is(err, ErrCADRenderRejected) {
					t.Fatalf("expected rejection, got %v", err)
				}
				if _, err := os.Stat(CADMeasurementsPath(dst)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("measurements published on rejection")
				}
				if tc.opts == nil {
					if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("rejected replacement PNG left behind")
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(CADMeasurementsPath(dst)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
