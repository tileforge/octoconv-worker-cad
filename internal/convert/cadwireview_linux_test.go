//go:build cadintegration

package convert

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

func TestIGESWireViewMatchesManifest(t *testing.T) {
	root := os.Getenv("CAD_IGES_CASES")
	if root == "" {
		t.Skip("set CAD_IGES_CASES to the pinned corpus directory")
	}
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil || len(helper) == 0 {
		t.Fatalf("sandbox unavailable: %v", err)
	}
	c := CADRenderConverter{CADConverter{}.WithSandbox(helper)}
	data, err := os.ReadFile(filepath.Join(root, "292.iges"))
	if err != nil {
		t.Fatal(err)
	}
	draw := func(view string) []byte {
		t.Helper()
		dir := t.TempDir()
		in, out := filepath.Join(dir, "drawing.iges"), filepath.Join(dir, "view.png")
		if err := os.WriteFile(in, data, 0600); err != nil {
			t.Fatal(err)
		}
		opts := map[string]any{}
		if view != "" {
			opts["view"] = view
		}
		if err := c.Convert(t.Context(), in, out, opts); err != nil {
			t.Fatalf("view %q: %v", view, err)
		}
		png, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return png
	}
	iso, auto := draw(CADViewIso), draw(CADViewAuto)
	if !bytes.Equal(draw(""), iso) || !bytes.Equal(auto, draw("top")) || bytes.Equal(iso, auto) {
		t.Fatal("expected the default isometric view and an explicit automatic plan view")
	}
}
