package convert

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Leave room for base64 encoding and the JSON envelope in a 256 KiB request.
const maxDraftPNG = 180 << 10

type previewPublisher interface {
	PublishPreview(context.Context, []byte)
}

// Reuse the validated, sealed mesh. The draft has no dimension labels or
// measurements and never writes into the final renderer's directory.
func (c CADRenderConverter) renderPreviewDraft(ctx context.Context, dir string, source cadRenderSource, o CADOpts, publisher previewPublisher) {
	if ctx.Err() != nil || *o.Size <= CADMinRenderSize {
		return
	}
	budget := 4 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		left := time.Until(deadline)
		if left < 10*time.Second {
			return
		}
		budget = min(budget, left/10)
	}
	draftCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	tmp, err := os.MkdirTemp(dir, ".draft-")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "draft.png")
	size := min(512, max(CADMinRenderSize, *o.Size/2))
	o.Size = &size
	o.RenderMode = "technical"
	o.Dimensions = new(bool)
	if _, err := c.renderStage(draftCtx, tmp, source, path, o); err != nil {
		return
	}
	f, _, err := OpenJobFile(path)
	if err != nil {
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxDraftPNG+1))
	if err != nil || len(raw) > maxDraftPNG {
		return
	}
	if _, err := JudgeCADPNG(bytes.NewReader(raw), size, o.Background); err != nil || draftCtx.Err() != nil {
		return
	}
	publisher.PublishPreview(draftCtx, raw)
}
