package convert

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"

	"github.com/tileforge/octoconv-worker-cad/internal/drawing"
)

// DrawingSheet uses the existing isolated readers and the sealed preview
// buffer. STEP and IGES have already been converted to millimetres by OCCT.
func (c CADConverter) DrawingSheet(ctx context.Context, format, target string, src []byte, opts map[string]any) ([][]byte, error) {
	if int64(len(src)) > cadMaxBytes(format) {
		return nil, ErrCADInputTooLarge
	}
	dir, err := os.MkdirTemp("", "octoconv-sheet-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "source."+format)
	if err := os.WriteFile(input, src, 0600); err != nil {
		return nil, err
	}
	if format != "stl" {
		if _, err := c.guardStage(ctx, dir, format, input); err != nil {
			return nil, err
		}
	}
	draftPath := filepath.Join(dir, cadMeasureDraftName)
	o := CADOpts{}.Resolved()
	mesh, verdict, err := c.preparePreviewMesh(ctx, dir, format, input, o, draftPath, true)
	if err != nil {
		return nil, err
	}
	defer mesh.Close()
	if verdict.Triangles > drawing.MaxTriangles || verdict.Segments > drawing.MaxSegments {
		return nil, ErrCADTooComplex
	}
	bounds, err := validatePreviewGeometry(mesh, verdict, format, o)
	if err != nil {
		return nil, err
	}
	if verdict.retryReference != nil {
		if err := verdict.saveStepDraft(ctx, mesh, bounds, draftPath); err != nil {
			return nil, err
		}
	}
	draft, err := parseCADMeasureDraft(draftPath)
	if err != nil || draft.Format != format || draft.Triangles != verdict.Triangles || draft.Segments != verdict.Segments || len(draft.BBox.Min) != 3 || len(draft.BBox.Max) != 3 {
		return nil, ErrCADMeasurementsInvalid
	}
	assume, _ := opts["assume_unit"].(string)
	unit, source, factor := sheetUnits(draft, assume)
	if factor <= 0 {
		return nil, ErrCADMeasurementsInvalid
	}
	model := drawing.Model{Format: format, Unit: unit, UnitSource: source}
	for i := range model.Dimensions {
		model.Dimensions[i] = (draft.BBox.Max[i] - draft.BBox.Min[i]) * factor
	}
	raw := make([]byte, verdict.Triangles*36+verdict.Segments*24)
	if _, err := mesh.ReadAt(raw, 0); err != nil {
		return nil, err
	}
	point := func() drawing.Point {
		var p drawing.Point
		for j := range p {
			p[j] = float64(math.Float32frombits(binary.LittleEndian.Uint32(raw))) * factor
			raw = raw[4:]
		}
		return p
	}
	model.Faces = make([]drawing.Triangle, verdict.Triangles)
	for i := range model.Faces {
		model.Faces[i] = drawing.Triangle{point(), point(), point()}
	}
	model.Wires = make([]drawing.Segment, verdict.Segments)
	for i := range model.Wires {
		model.Wires[i] = drawing.Segment{point(), point()}
	}
	sheet, _ := opts["sheet"].(string)
	if sheet == "" {
		sheet = "a3"
	}
	projection, _ := opts["projection"].(string)
	if projection == "" {
		projection = "first_angle"
	}
	body, report, err := drawing.Sheet(ctx, model, drawing.Options{Sheet: sheet, Projection: projection, Hidden: opts["hidden_lines"] == true}, target)
	if errors.Is(err, drawing.ErrComplex) {
		return nil, ErrCADTooComplex
	}
	if errors.Is(err, drawing.ErrEmpty) {
		return nil, ErrCADEmptyResult
	}
	if err != nil {
		return nil, err
	}
	return [][]byte{body, report}, nil
}

// OCCT produces millimetres even when the IGES measurement draft has
// no invertible applied factor. Only raw STL coordinates need scaling.
func sheetUnits(d cadMeasureDraft, assume string) (string, string, float64) {
	if d.Format == "stl" {
		if assume != "" {
			return assume, "client_assumed", cadMMPerUnit[assume]
		}
		return "mm", "default_assumed", 1
	}
	if d.DeclaredUnitRaw != "" {
		return "unspecified", "none", 1
	}
	if d.DeclaredUnit != "" {
		if _, ok := cadMMPerUnit[d.DeclaredUnit]; ok {
			return d.DeclaredUnit, "declared", 1
		}
		return "unspecified", "none", 1
	}
	return "mm", "default_assumed", 1
}
