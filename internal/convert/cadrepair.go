package convert

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
)

// Bound the topology graph independently of the preview path.
const CADMaxRepairTriangles = 1_000_000

// RepairSTL runs the STL parser in the same isolated stage as model previews.
// The input, output and report have different names in a fresh job directory.
func (c CADConverter) RepairSTL(ctx context.Context, dir string, fill bool) error {
	input := filepath.Join(dir, "source.stl")
	output := filepath.Join(dir, "repaired.stl")
	report := filepath.Join(dir, "report.json")
	x, err := c.cadStage(dir, nil, []string{"cad-stl"})
	if err != nil {
		return err
	}
	timeout := c.meshTimeout()
	stage, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	flag := "--repair-report"
	if fill {
		flag = "--repair-fill-report"
	}
	out, cpu, err := x.runBounded(stage, cadOutputLimit, "cad-stl", flag, report, "--output", output,
		"--max-triangles", strconv.Itoa(CADMaxRepairTriangles), "--max-bytes", strconv.Itoa(CADMaxSTLBytes), input)
	v, err := classifyCADStage(cadStageMesh, ctx, stage, timeout, out, cpu, err)
	if err != nil {
		return err
	}
	n, _, err := judgeBinarySTL(output)
	if err != nil {
		return err
	}
	if err := requireSTLMatchesVerdict(n, v); err != nil {
		return err
	}
	f, info, err := OpenJobFile(report)
	if err != nil {
		return err
	}
	defer f.Close()
	if info.Size() > 1<<20 {
		return ErrCADTooComplex
	}
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return err
	}
	return validateRepairReport(raw, n, fill)
}

func validateRepairReport(raw []byte, n int, fill bool) error {
	type stats struct {
		Triangles int `json:"triangles"`
	}
	var r struct {
		Version       int    `json:"schema_version"`
		Format        string `json:"format"`
		Before, After stats
		Fill          *bool `json:"fill_holes"`
		Filled        int   `json:"filled_holes"`
		Degenerate    int   `json:"removed_degenerate"`
		Duplicate     int   `json:"removed_duplicates"`
		Flipped       int   `json:"flipped_faces"`
		Review        *bool `json:"review_required"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Version != 1 || r.Format != "stl" || r.Fill == nil || *r.Fill != fill || r.Review == nil ||
		n < 1 || n > CADMaxRepairTriangles || r.After.Triangles != n || r.Before.Triangles < 1 || r.Before.Triangles > CADMaxRepairTriangles ||
		r.Flipped < 0 || r.Flipped > n || r.Filled < 0 || r.Filled >= n || !fill && r.Filled != 0 ||
		r.Degenerate < 0 || r.Duplicate < 0 || r.Degenerate >= r.Before.Triangles || r.Duplicate >= r.Before.Triangles ||
		r.Before.Triangles-r.Degenerate-r.Duplicate+r.Filled != n {
		return fmt.Errorf("%w: inconsistent STL repair report", ErrCADEmptyResult)
	}
	return nil
}
