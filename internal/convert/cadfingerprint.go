package convert

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
)

// FingerprintSTEP runs the STEP guard before the isolated, time-bounded OCCT reader.
func (c CADConverter) FingerprintSTEP(ctx context.Context, dir string) error {
	in := filepath.Join(dir, "source.step")
	if _, err := c.guardStage(ctx, dir, "step", in); err != nil {
		return err
	}
	stage, err := c.cadStage(dir, cadMeshReadOnly, []string{"cad-fingerprint"})
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(ctx, c.meshTimeout())
	defer cancel()
	_, _, err = stage.runBounded(work, cadOutputLimit, "cad-fingerprint", in, filepath.Join(dir, "fingerprint.json"))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if work.Err() != nil {
		return ErrCADMeshTimeout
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
