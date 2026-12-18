//go:build cadintegration

package convert

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

// The test executable doubles as the worker's Landlock helper in the model image.
func TestMain(m *testing.M) {
	if sandbox.RunExecModeIfRequested(os.Args) {
		return
	}
	os.Exit(m.Run())
}

func TestCADShaderPreflight(t *testing.T) {
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil || len(helper) == 0 {
		t.Fatalf("expected a confined worker, got %v", err)
	}
	cold := CADConverter{}.WithSandbox(helper)
	warm := cold
	warm.WarmMetalShaders = true
	if err := CADPreflight(t.Context(), &warm); err != nil {
		t.Fatal(err)
	}
	if warm.shaders == nil {
		t.Fatal("model image did not yield a Mesa shader seed")
	}

	render := func(t *testing.T, c CADConverter, opts map[string]any) []byte {
		t.Helper()
		dir := t.TempDir()
		src, dst := filepath.Join(dir, "fixture.step"), filepath.Join(dir, "preview.png")
		if err := os.WriteFile(src, cadPreflightSTEP, 0o600); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := (CADRenderConverter{c}).Convert(t.Context(), src, dst, opts); err != nil {
			t.Fatal(err)
		}
		t.Logf("warmed=%t duration=%s", c.shaders != nil, time.Since(start))
		if files, err := filepath.Glob(filepath.Join(dir, ".cad-shaders-*")); err != nil || len(files) > 0 {
			t.Fatalf("left cache behind: %v, %v", files, err)
		}
		data, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, opts := range map[string]map[string]any{
		"technical":   {"render_mode": "technical"},
		"realistic":   {"render_mode": "realistic"},
		"brushed":     {"material": "copper", "finish": "brushed"},
		"sandblasted": {"material": "aluminum", "color": "blue", "finish": "sandblasted", "background": "transparent"},
		"anodized":    {"material": "aluminum", "color": "blue", "finish": "anodized", "background": "transparent"},
	} {
		t.Run(name, func(t *testing.T) {
			if !bytes.Equal(render(t, cold, opts), render(t, warm, opts)) {
				t.Fatal("warming changed the rendered PNG")
			}
		})
	}
}
