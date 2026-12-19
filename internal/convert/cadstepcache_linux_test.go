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
	t.Setenv("CAD_STEP_CACHE_MAX_ENTRIES", "2")
	t.Setenv("CAD_STEP_CACHE_MAX_MIB", "64")
	t.Setenv("CAD_STEP_CACHE_TTL", "1m")
	cache, err := STEPPreviewCacheFromEnv()
	if err != nil || cache == nil {
		t.Fatalf("cache setup: %v", err)
	}
	t.Cleanup(cache.Clear)
	renderer := CADRenderConverter{CADConverter: CADConverter{}.WithSandbox(helper)}
	scoped := renderer.WithSTEPPreviewCache(cache, strings.Repeat("a", 64))
	current := func() *stepGeometry {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.recent.Len() == 0 {
			return nil
		}
		return cache.recent.Front().Value.(*stepCacheEntry).geometry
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
	draw(renderer.WithSTEPPreviewCache(cache, strings.Repeat("b", 64)), opts)
	second := current()
	if second == nil || second == first {
		t.Fatal("geometry crossed client scopes")
	}
	draw(scoped, opts)
	if current() != first {
		t.Fatal("first client lost its cached mesh")
	}
	draw(renderer.WithSTEPPreviewCache(cache, strings.Repeat("c", 64)), opts)
	if cache.get(second.key) != nil || cache.get(first.key) != first {
		t.Fatal("expected only the least recently used client mesh to be evicted")
	}
}
