package convert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

// Reserve time for a fresh preview attempt. Shorter caller budgets and
// explicit quality requests retain the existing single-attempt behavior.
const (
	igesStandardBudget = 20 * time.Second
	igesDraftReserve   = 15 * time.Second
)

func (c CADConverter) preparePreviewMesh(ctx context.Context, jobDir, format, input string, o CADOpts, draftPath string, defaultQuality bool) (*os.File, cadVerdict, error) {
	if format != "iges" || !defaultQuality || o.Quality != CADQualityStd {
		return c.previewAttempt(ctx, jobDir, format, input, o, draftPath)
	}
	return c.igesPreview(ctx, jobDir, input, o, draftPath, igesStandardBudget, igesDraftReserve)
}

func (c CADConverter) previewAttempt(ctx context.Context, dir, format, input string, o CADOpts, draft string) (*os.File, cadVerdict, error) {
	mesh, err := newRenderMesh(dir)
	if err != nil {
		return nil, cadVerdict{}, fmt.Errorf("cad: create preview mesh: %w", err)
	}
	v, err := c.previewMeshStage(ctx, dir, format, input, o, draft, mesh)
	if err != nil {
		mesh.Close()
		return nil, v, err
	}
	return mesh, v, nil
}

func (c CADConverter) igesPreview(ctx context.Context, dir, input string, o CADOpts, draft string, first, reserve time.Duration) (*os.File, cadVerdict, error) {
	budget := c.meshTimeout()
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline))
	}
	if budget < first+reserve {
		return c.previewAttempt(ctx, dir, "iges", input, o, draft)
	}
	// Each helper is killed and reaped at its own deadline. No triangles
	// from a timed-out helper can reach the next attempt's descriptor.
	end := time.Now().Add(budget)
	c.MeshTimeout = first
	mesh, v, err := c.previewAttempt(ctx, dir, "iges", input, o, draft)
	if !errors.Is(err, ErrCADMeshTimeout) || ctx.Err() != nil {
		return mesh, v, err
	}
	if _, statErr := os.Lstat(draft); !errors.Is(statErr, os.ErrNotExist) {
		return nil, v, err
	}
	// Retain the remaining allowance for legitimate large imports.
	c.MeshTimeout = time.Until(end)
	if c.MeshTimeout <= 0 {
		return nil, v, err
	}
	o.Quality = "draft"
	return c.previewAttempt(ctx, dir, "iges", input, o, draft)
}
