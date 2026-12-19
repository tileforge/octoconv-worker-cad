//go:build cadintegration

package convert

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

type draftCapture struct {
	drafts [][]byte
	stage  string
}

func (d *draftCapture) Stage(update StageUpdate) { d.stage = update.Stage }
func (d *draftCapture) PublishPreview(_ context.Context, png []byte) {
	if d.stage == "render" {
		d.drafts = append(d.drafts, png)
	}
}

func TestProgressivePreviewInSandbox(t *testing.T) {
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil || len(helper) == 0 {
		t.Fatalf("no sandbox: %v", err)
	}
	plain := CADRenderConverter{CADConverter: CADConverter{}.WithSandbox(helper)}
	var cache STEPPreviewCache
	t.Cleanup(cache.Clear)
	scoped := plain.WithSTEPPreviewCache(&cache, strings.Repeat("a", 64))
	draw := func(renderer CADRenderConverter, mode string, enabled, want bool) ([]byte, []byte) {
		t.Helper()
		dir := t.TempDir()
		src, out := filepath.Join(dir, "fixture.step"), filepath.Join(dir, "view.png")
		if err := os.WriteFile(src, cadPreflightSTEP, 0600); err != nil {
			t.Fatal(err)
		}
		d := new(draftCapture)
		options := map[string]any{"progressive": enabled, "render_mode": mode}
		if err := renderer.ConvertWithStages(t.Context(), src, out, options, d); err != nil {
			t.Fatal(err)
		}
		if len(d.drafts) > 1 || (len(d.drafts) == 1) != want || d.stage != "judge" {
			t.Fatalf("got %d drafts, want %v, last stage %s", len(d.drafts), want, d.stage)
		}
		if want {
			cfg, err := png.DecodeConfig(bytes.NewReader(d.drafts[0]))
			if err != nil || cfg.Width != 512 || cfg.Height != 512 {
				t.Fatalf("draft: %+v %v", cfg, err)
			}
		}
		if paths, _ := filepath.Glob(filepath.Join(dir, ".draft-*")); len(paths) > 0 {
			t.Fatal("draft files retained")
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
	for _, mode := range []string{"technical", "realistic"} {
		cache.Clear()
		original, measures := draw(plain, mode, false, false)
		for _, cold := range []bool{true, false} {
			frame, meta := draw(scoped, mode, true, cold)
			if !bytes.Equal(frame, original) || !bytes.Equal(meta, measures) {
				t.Fatal("final output changed")
			}
		}
	}
}
