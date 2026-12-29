package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

const (
	compareOperation  = "compare"
	compareCapability = "octoconv.compare.cad"
)

func (a assignmentJSON) validatedOutputs(operation string) ([]fileLinkJSON, bool) {
	if operation != compareOperation {
		primary, measure, ok := assignmentOutputs(a.Outputs)
		if !ok || !oneLink(a.Inputs, "source") || (measure != nil && operation != convert.OperationRender) {
			return nil, false
		}
		if measure != nil {
			return []fileLinkJSON{primary, *measure}, true
		}
		return []fileLinkJSON{primary}, true
	}
	if a.CapabilityID != compareCapability || a.CapabilityVersion != 1 || len(a.Inputs) != 2 || len(a.Outputs) != 3 {
		return nil, false
	}
	for i, link := range a.Inputs {
		if link.Role != "source" || link.Ordinal != i || link.Format != "step" || link.Href == "" {
			return nil, false
		}
	}
	for i, link := range a.Outputs {
		if link.Role != [3]string{"primary", "report", "preview"}[i] || link.Ordinal != i || link.Format != [3]string{"glb", "json", "png"}[i] || link.Href == "" {
			return nil, false
		}
	}
	return a.Outputs, true
}

func compareOptions(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	invalid := errors.New("expected optional boolean align")
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, _ := d.Token(); !json.Valid(raw) || t != json.Delim('{') {
		return nil, invalid
	}
	if !d.More() {
		return nil, nil
	}
	name, _ := d.Token()
	value, _ := d.Token()
	align, ok := value.(bool)
	if name != "align" || !ok || d.More() {
		return nil, invalid
	}
	return map[string]any{"align": align}, nil
}

func (c *protocolClient) compare(ctx context.Context, a assignmentJSON, before []byte, align bool) ([][]byte, error) {
	if c.diff == nil {
		return nil, errors.New("CAD model stack required")
	}
	if len(before) > convert.CADMaxSTEPBytes {
		return nil, convert.ErrCADInputTooLarge
	}
	after, err := c.getFile(ctx, a.Inputs[1].Href)
	if err != nil {
		return nil, err
	}
	if len(after) > convert.CADMaxSTEPBytes {
		return nil, convert.ErrCADInputTooLarge
	}
	dir, err := os.MkdirTemp("", "octoconv-diff-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err = os.WriteFile(filepath.Join(dir, "before.step"), before, 0600); err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dir, "after.step"), after, 0600); err != nil {
		return nil, err
	}
	if err = c.diff.CompareSTEP(ctx, dir, align); err != nil {
		return nil, err
	}
	var bodies [][]byte
	for i, name := range []string{"diff.glb", "report.json", "preview.png"} {
		limit := [3]int64{64 << 20, 1 << 20, 8 << 20}[i]
		if a.Limits.MaxOutputBytes > 0 {
			limit = min(limit, a.Limits.MaxOutputBytes)
		}
		b, err := readLimitedJobFile(filepath.Join(dir, name), limit)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, b)
	}
	if !json.Valid(bodies[1]) || !validDiffPreview(bodies[2]) {
		return nil, convert.ErrCADRenderRejected
	}
	return bodies, nil
}

func validDiffPreview(raw []byte) bool {
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 1440 || cfg.Height != 1440 {
		return false
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	for y := 0; y < cfg.Height; y++ {
		for x := 0; x < cfg.Width; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a > 0 && max(r, g, b)-min(r, g, b) > 1024 {
				return true
			}
		}
	}
	return false
}
