package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

const (
	repairOperation  = "repair"
	repairCapability = "octoconv.repair.cad"
)

func (a assignmentJSON) repairOutputs() ([]fileLinkJSON, bool) {
	if a.CapabilityID != repairCapability || a.CapabilityVersion != 1 || !oneLink(a.Inputs, "source") || a.Inputs[0].Format != "stl" || len(a.Outputs) != 2 {
		return nil, false
	}
	primary, report := a.Outputs[0], a.Outputs[1]
	if primary.Role != "primary" || primary.Ordinal != 0 || primary.Format != "stl" || primary.Href == "" ||
		report.Role != "report" || report.Ordinal != 1 || report.Format != "json" || report.Href == "" {
		return nil, false
	}
	return a.Outputs, true
}

func repairOptions(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	bad := errors.New("expected optional boolean fill_holes")
	d := json.NewDecoder(bytes.NewReader(raw))
	if start, _ := d.Token(); !json.Valid(raw) || start != json.Delim('{') {
		return nil, bad
	}
	if !d.More() {
		return nil, nil
	}
	k, _ := d.Token()
	v, _ := d.Token()
	flag, ok := v.(bool)
	if k != "fill_holes" || !ok || d.More() {
		return nil, bad
	}
	return map[string]any{"fill_holes": flag}, nil
}

func (c *protocolClient) repair(ctx context.Context, src []byte, fill bool, limit int64) ([][]byte, error) {
	if c.diff == nil {
		return nil, errors.New("CAD model stack required")
	}
	if len(src) > convert.CADMaxSTLBytes {
		return nil, convert.ErrCADInputTooLarge
	}
	dir, err := os.MkdirTemp("", "octoconv-repair-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "source.stl"), src, 0600); err != nil {
		return nil, err
	}
	if err := c.diff.RepairSTL(ctx, dir, fill); err != nil {
		return nil, err
	}
	results := make([][]byte, 2)
	for i, name := range []string{"repaired.stl", "report.json"} {
		maxBytes := [2]int64{convert.CADMaxSTLBytes, 1 << 20}[i]
		if limit > 0 {
			maxBytes = min(maxBytes, limit)
		}
		results[i], err = readLimitedJobFile(filepath.Join(dir, name), maxBytes)
		if err != nil {
			return nil, err
		}
	}
	return results, nil
}
