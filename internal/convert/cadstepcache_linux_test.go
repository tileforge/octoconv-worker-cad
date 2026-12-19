//go:build cadintegration

package convert

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

func TestSTEPPreviewCacheRerenders(t *testing.T) {
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil || len(helper) == 0 {
		t.Fatalf("sandbox unavailable: %v", err)
	}
	var cache STEPPreviewCache
	t.Cleanup(cache.Clear)
	renderer := CADRenderConverter{CADConverter: CADConverter{}.WithSandbox(helper)}
	scoped := renderer.WithSTEPPreviewCache(&cache, strings.Repeat("a", 64))
	current := func() *stepGeometry {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return cache.current
	}
	draw := func(worker CADRenderConverter, opts map[string]any) ([]byte, []byte) {
		t.Helper()
		dir := t.TempDir()
		input, out := filepath.Join(dir, "model.step"), filepath.Join(dir, "result.png")
		if err := os.WriteFile(input, cadPreflightSTEP, 0600); err != nil {
			t.Fatal(err)
		}
		if err := worker.Convert(t.Context(), input, out, opts); err != nil {
			t.Fatal(err)
		}
		img, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := os.ReadFile(CADMeasurementsPath(out))
		if err != nil {
			t.Fatal(err)
		}
		return img, doc
	}
	original, doc := draw(scoped, nil)
	first := current()
	if first == nil {
		t.Fatal("first render did not populate cache")
	}
	opts := map[string]any{"view": "front", "material": "copper", "finish": "polished", "size": 512}
	warm, measured := draw(scoped, opts)
	if current() != first || bytes.Equal(original, warm) || !bytes.Equal(doc, measured) {
		t.Fatal("failed to reuse geometry for a new view")
	}
	cold, control := draw(renderer, opts)
	if !bytes.Equal(cold, warm) || !bytes.Equal(control, measured) {
		t.Fatal("warm and independent render differ")
	}
	draw(renderer.WithSTEPPreviewCache(&cache, strings.Repeat("b", 64)), opts)
	if current() == first {
		t.Fatal("geometry crossed client scopes")
	}
}
