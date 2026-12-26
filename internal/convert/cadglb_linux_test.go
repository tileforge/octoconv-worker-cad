//go:build cadintegration

package convert

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

func TestGLBModelExport(t *testing.T) {
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil || len(helper) == 0 {
		t.Fatalf("sandbox unavailable: %v", err)
	}
	c := CADConverter{}.WithSandbox(helper)
	cases := map[string][]byte{"inch.step": cadPreflightSTEP, "wire.iges": sparseStarIGES}
	root := os.Getenv("CAD_GLB_CASES")
	if root != "" {
		files, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			switch NormalizeFormat(filepath.Ext(f.Name())) {
			case "step", "iges", "stl":
				data, err := os.ReadFile(filepath.Join(root, f.Name()))
				if err != nil {
					t.Fatal(err)
				}
				cases[f.Name()] = data
			}
		}
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			input, output := filepath.Join(dir, name), filepath.Join(dir, "out.glb")
			if err := os.WriteFile(input, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := c.Convert(t.Context(), input, output, nil); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(output)
			if err != nil || len(b) < 32 || string(b[:4]) != "glTF" {
				t.Fatal("invalid GLB")
			}
			if root != "" {
				if err := os.WriteFile(filepath.Join(root, name+".glb"), b, 0600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
