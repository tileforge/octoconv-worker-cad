//go:build cadintegration

package convert

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

// All six STEP failures from the original 300-model run, including the
// inputs rejected by the guard. The files remain outside the repository.
func TestVerifiedStepCorpus(t *testing.T) {
	root := os.Getenv("CAD_STEP_CASES")
	if root == "" {
		t.Skip("set CAD_STEP_CASES to the pinned corpus directory")
	}
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil {
		t.Fatal(err)
	}
	c := CADConverter{}.WithSandbox(helper)
	if err := CADPreflight(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	if !c.stepFallback {
		t.Fatal("expected the STEP fallback image")
	}
	for _, tc := range []struct {
		file, sha string
		solids    int
		volume    float64
		want      error
	}{
		{"101.step", "82c055acbed781e623d8c32acfdec2254400104f2cfa21ddbc2ba0e8b80797da", 0, 0, ErrCADTooComplex},
		{"102.step", "eb7976c3a5c650bffc500b84aca7e6ad5abe6fdb593bf81601644e5acafe8ca1", 0, 0, ErrCADTooComplex},
		{"105.step", "72429e36faa736a3bd863292944d296f86491631824cb9203664fddb1b696cfd", 10, 61987.15845485646, nil},
		{"119.step", "8fd5dd42db2723f611e99938adebebfbff3bbaa794aaa84d1b4d835789ab126b", 0, 0, ErrCADUnreadable},
		{"120.step", "c1805ac3f71703243e7c2b48a514d903bf361ccfa43a213e3f5f315ac95db42f", 0, 0, ErrCADUnreadable},
		{"145.step", "672d2b576cd5cd2260045705b5162aa640b84522b674557de56f40d17da4ed8a", 26, 3854779.594854705, nil},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(root, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprintf("%x", sha256.Sum256(data)) != tc.sha {
				t.Fatal("unexpected input hash")
			}
			dir := t.TempDir()
			src, dst := filepath.Join(dir, tc.file), filepath.Join(dir, "out.png")
			if err := os.WriteFile(src, data, 0o600); err != nil {
				t.Fatal(err)
			}
			err = (CADRenderConverter{c}).Convert(t.Context(), src, dst, map[string]any{"render_mode": "technical"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				for _, path := range []string{dst, CADMeasurementsPath(dst), filepath.Join(dir, cadMeasureDraftName)} {
					if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("unexpected output %s", path)
					}
				}
				return
			}
			raw, err := os.ReadFile(CADMeasurementsPath(dst))
			if err != nil {
				t.Fatal(err)
			}
			doc, err := measurements.Validate(raw)
			if err != nil {
				t.Fatal(err)
			}
			if len(doc.Bodies) != tc.solids || doc.ClosedSolids == nil || *doc.ClosedSolids != tc.solids ||
				doc.Unit != "mm" || doc.UnitSource != measurements.SourceDeclared || doc.Volume == nil ||
				!stepClose(*doc.Volume, tc.volume, 1e-8) {
				t.Fatalf("incomplete or incorrect OCCT measurements: %s", raw)
			}
		})
	}
}
