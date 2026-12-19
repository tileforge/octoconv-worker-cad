//go:build cadintegration

package convert

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

func TestIGESHeavyPreview(t *testing.T) {
	root := os.Getenv("CAD_IGES_CASES")
	if root == "" {
		t.Skip("set CAD_IGES_CASES to the pinned corpus directory")
	}
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil || len(helper) == 0 {
		t.Fatalf("sandbox unavailable: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "267.iges"))
	if err != nil {
		t.Fatal(err)
	}
	c := CADRenderConverter{CADConverter{}.WithSandbox(helper)}
	var baseline []byte
	for _, opts := range []map[string]any{{"quality": "draft"}, nil} {
		dir := t.TempDir()
		in, out := filepath.Join(dir, "spring.iges"), filepath.Join(dir, "out.png")
		if err := os.WriteFile(in, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := c.Convert(t.Context(), in, out, opts); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(CADMeasurementsPath(out))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := measurements.Validate(raw)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Volume != nil || doc.Area != nil || doc.VolumeNullReason != "invalid_solid" {
			t.Fatal("unverified mass properties")
		}
		if baseline != nil && !bytes.Equal(baseline, raw) {
			t.Fatal("retry changed the measurement document")
		}
		baseline = raw
	}
}
