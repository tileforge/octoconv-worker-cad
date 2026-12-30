package convert

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// ErrCADCompareSolid identifies an unsupported shape after a successful STEP read.
var ErrCADCompareSolid = errors.New("CAD comparison requires valid closed solids in each STEP file")

// Reserve the last two seconds of the enclosing deadline for mandatory
// output. The optional reader also enforces its own independent timeout.
func (stage *engineExec) withHoleDeadline(ctx context.Context) {
	if deadline, ok := ctx.Deadline(); ok {
		cutoff := deadline.Add(-2 * time.Second).UnixMilli()
		stage.env = append(stage.env, "CAD_HOLE_CUTOFF_MS="+strconv.FormatInt(cutoff, 10))
	}
}

// CompareSTEP runs both guards before passing the ordered pair to OCCT.
// The renderer and the GLB writer share the same triangulated boolean solids.
func (c CADConverter) CompareSTEP(ctx context.Context, dir string, align bool) error {
	before, after := filepath.Join(dir, "before.step"), filepath.Join(dir, "after.step")
	for _, path := range []string{before, after} {
		if _, err := c.guardStage(ctx, dir, "step", path); err != nil {
			return err
		}
	}
	stage, err := c.cadStage(dir, cadRenderReadOnly, []string{"cad-diff"})
	if err != nil {
		return err
	}
	mesh, err := newRenderMesh(dir)
	if err != nil {
		return err
	}
	defer mesh.Close()
	stage.files = []*os.File{mesh}
	stage.withHoleDeadline(ctx)
	mode := "original"
	if align {
		mode = "auto"
	}
	_, _, err = stage.runBounded(ctx, cadOutputLimit, "cad-diff", before, after, mode, "3", filepath.Join(dir, "report.json"), filepath.Join(dir, "preview.png"))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			switch exit.ExitCode() {
			case 2:
				return ErrCADUnreadable
			case 3:
				return ErrCADTooComplex
			case 4:
				return ErrCADCompareSolid
			}
		}
		return err
	}
	info, err := mesh.Stat()
	if err != nil {
		return err
	}
	if info.Size() > 1200000*44 {
		return ErrCADTooComplex
	}
	m, err := readModelMesh(ctx, mesh, cadVerdict{Triangles: int(info.Size() / 44)}, "step")
	if err != nil {
		return err
	}
	report, _, err := OpenJobFile(filepath.Join(dir, "report.json"))
	if err != nil {
		return err
	}
	defer report.Close()
	data, err := io.ReadAll(io.LimitReader(report, (1<<20)+1))
	if err != nil {
		return err
	}
	var doc struct {
		BOM      json.RawMessage `json:"bom"`
		Features json.RawMessage `json:"features"`
		Origin   []float64       `json:"mesh_origin_mm"`
	}
	if len(data) > 1<<20 || json.Unmarshal(data, &doc) != nil || len(doc.Origin) != 3 {
		return ErrCADEmptyResult
	}
	for i, v := range doc.Origin {
		if math.Abs(v) > 1e9 {
			return ErrCADEmptyResult
		}
		m.originMM[i] = v
	}
	m.features = doc.Features
	m.bom = doc.BOM
	return m.writeGLB(ctx, filepath.Join(dir, "diff.glb"), "cad-diff")
}
