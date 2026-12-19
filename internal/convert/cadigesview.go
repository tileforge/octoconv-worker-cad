package convert

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"time"
)

func retryIGESView(format, requested string, err error, facts CADPixelFacts, background string) bool {
	return format == "iges" && (requested == "" || requested == CADViewAuto) &&
		errors.Is(err, errCADViewCoverage) && facts.Frac <= cadBlobFracMax && cadJudgeAlpha(&facts, background) == nil
}

// The ordinary auto camera rewards visible relief. A rejected frame instead
// needs coverage. Sum projected triangle areas on the three axial planes and
// normalize by the square frame the parallel camera would use. This is a
// ranking only, as overlapping triangles can overestimate the visible area.
func igesCoverageView(ctx context.Context, mesh *os.File, triangles int, bounds stlBounds, previous string) (string, error) {
	var area [3]float64
	const stride = 36
	block := make([]byte, stlBlockTriangle*stride)
	// Only the sealed XYZ plane belongs to the projection, never style bytes.
	r := io.NewSectionReader(mesh, 0, int64(triangles)*stride)
	for remaining := triangles; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n := min(remaining, stlBlockTriangle)
		if _, err := io.ReadFull(r, block[:n*stride]); err != nil {
			return "", err
		}
		for i := range n {
			var ab, ac [3]float64
			for k := range 3 {
				p := block[i*stride+k*4:]
				x := float64(math.Float32frombits(binary.LittleEndian.Uint32(p)))
				ab[k] = float64(math.Float32frombits(binary.LittleEndian.Uint32(p[12:]))) - x
				ac[k] = float64(math.Float32frombits(binary.LittleEndian.Uint32(p[24:]))) - x
			}
			area[0] += math.Abs(ab[1]*ac[2] - ab[2]*ac[1])
			area[1] += math.Abs(ab[2]*ac[0] - ab[0]*ac[2])
			area[2] += math.Abs(ab[0]*ac[1] - ab[1]*ac[0])
		}
		remaining -= n
	}
	spans := bounds.Extents()
	best, score := "", 0.
	for axis, views := range [3][2]string{{"left", "right"}, {"front", "back"}, {"top", "bottom"}} {
		if previous == views[0] || previous == views[1] {
			continue
		}
		span := max(spans[(axis+1)%3], spans[(axis+2)%3])
		if span > 0 && area[axis] > score*span*span {
			best, score = views[0], area[axis]/(span*span)
		}
	}
	return best, nil
}

func readCADPreview(path string, opts CADOpts, viewport int) (image.Image, CADPixelFacts, error) {
	f, _, err := OpenJobFile(path)
	if err != nil {
		return nil, CADPixelFacts{}, fmt.Errorf("cad: %w: no image at %s: %v", ErrCADRenderRejected, path, err)
	}
	defer f.Close()
	return cadJudgeViewport(f, *opts.Size, viewport, opts.Background)
}

// An alternative view must reveal a surface. A thin profile can be correct
// when explicitly requested, but should not replace a rejected overview.
func (c CADRenderConverter) recoverIGESView(ctx context.Context, deadline time.Time, source cadRenderSource, triangles int, bounds stlBounds, jobDir, outPath string, opts CADOpts, previous string, rejection error) (cadCamera, image.Image, error) {
	if err := os.Remove(outPath); err != nil {
		return cadCamera{}, nil, err
	}
	// A single extra draw shares the original render budget.
	retryCtx, cancel := context.WithTimeoutCause(ctx, min(time.Until(deadline), 10*time.Second), ErrCADRenderTimeout)
	defer cancel()
	view, err := igesCoverageView(retryCtx, source.mesh, triangles, bounds, previous)
	if err != nil && retryCtx.Err() != nil {
		return cadCamera{}, nil, context.Cause(retryCtx)
	}
	if err != nil {
		return cadCamera{}, nil, err
	}
	if view == "" {
		return cadCamera{}, nil, rejection
	}
	opts.View = view
	camera, err := c.renderStage(retryCtx, jobDir, source, outPath, opts)
	if err != nil {
		os.Remove(outPath)
		// renderStage sees the retry context as its parent. Preserve the
		// worker's timeout classification when our own deadline fired.
		if errors.Is(context.Cause(retryCtx), ErrCADRenderTimeout) && !errors.Is(err, ErrEngineSandboxUnavailable) {
			return cadCamera{}, nil, fmt.Errorf("cad: IGES view retry: %w", ErrCADRenderTimeout)
		}
		return cadCamera{}, nil, err
	}
	img, facts, err := readCADPreview(outPath, opts, source.layout.viewport(camera, bounds, *opts.Size))
	if err != nil || facts.Mode != "blob" {
		os.Remove(outPath)
		return cadCamera{}, nil, rejection
	}
	return camera, img, nil
}
