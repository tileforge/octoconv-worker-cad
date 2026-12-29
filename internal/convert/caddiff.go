package convert

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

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
	return m.writeGLB(ctx, filepath.Join(dir, "diff.glb"), "cad-diff")
}
