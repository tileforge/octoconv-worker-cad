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
	compareOperation         = "compare"
	drawingCompareCapability = "octoconv.compare.caddraw"
	compareCapability        = "octoconv.compare.cad"
)

func (a assignmentJSON) validatedOutputs(operation string) ([]fileLinkJSON, bool) {
	if operation == fingerprintOperation || a.CapabilityID == fingerprintCapability {
		return a.Outputs, operation == fingerprintOperation && a.CapabilityID == fingerprintCapability && a.CapabilityVersion == 1 &&
			oneLink(a.Inputs, "source") && a.Inputs[0].Format == "step" &&
			oneLink(a.Outputs, "primary") && a.Outputs[0].Format == "json"
	}
	if operation == drawingOperation {
		return a.drawingOutputs()
	}
	if operation == repairOperation {
		return a.repairOutputs()
	}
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
	if a.CapabilityVersion != 1 || len(a.Inputs) != 2 || len(a.Outputs) != 3 {
		return nil, false
	}
	source, target := "step", "glb"
	if a.CapabilityID == drawingCompareCapability {
		source, target = a.Inputs[0].Format, "png"
		if source != "pdf" && source != "dxf" {
			return nil, false
		}
	} else if a.CapabilityID != compareCapability {
		return nil, false
	}
	for i, link := range a.Inputs {
		if link.Role != "source" || link.Ordinal != i || link.Format != source || link.Href == "" {
			return nil, false
		}
	}
	for i, link := range a.Outputs {
		if link.Role != [3]string{"primary", "report", "preview"}[i] || link.Ordinal != i || link.Format != [3]string{target, "json", "png"}[i] || link.Href == "" {
			return nil, false
		}
	}
	return a.Outputs, true
}

func compareOptions(raw []byte) (map[string]any, error) { return parseDiffOptions(raw, false) }

func parseDiffOptions(raw []byte, pdf bool) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	invalid := errors.New("invalid comparison options")
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, _ := d.Token(); !json.Valid(raw) || t != json.Delim('{') {
		return nil, invalid
	}
	var opts map[string]any
	for d.More() {
		key, _ := d.Token()
		name, ok := key.(string)
		if !ok || opts[name] != nil {
			return nil, invalid
		}
		if opts == nil {
			opts = make(map[string]any)
		}
		switch name {
		case "align":
			value, _ := d.Token()
			flag, ok := value.(bool)
			if !ok {
				return nil, invalid
			}
			opts[name] = flag
		case "page", "revision_page":
			var page int
			if !pdf || d.Decode(&page) != nil || page < 1 || page > 1000 {
				return nil, invalid
			}
			opts[name] = page
		default:
			return nil, invalid
		}
	}
	return opts, nil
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

func (c *protocolClient) compareDrawings(ctx context.Context, a assignmentJSON, before []byte, opts map[string]any) ([][]byte, error) {
	if len(before) >= convert.MaxDrawingPairBytes {
		return nil, convert.ErrCADInputTooLarge
	}
	after, err := c.getFile(ctx, a.Inputs[1].Href)
	if err != nil {
		return nil, err
	}
	page, _ := opts["page"].(int)
	revision, _ := opts["revision_page"].(int)
	bodies, err := c.drawingDiff.CompareDrawings(ctx, a.Inputs[0].Format, [2][]byte{before, after}, convert.DrawingOptions{Align: opts["align"] == true, Page: page, RevisionPage: revision})
	if err != nil {
		return nil, err
	}
	for i, data := range bodies {
		limit := [3]int64{16 << 20, 1 << 20, 8 << 20}[i]
		if a.Limits.MaxOutputBytes > 0 {
			limit = min(limit, a.Limits.MaxOutputBytes)
		}
		if int64(len(data)) > limit {
			return nil, convert.ErrCADRenderRejected
		}
	}
	return bodies, nil
}
