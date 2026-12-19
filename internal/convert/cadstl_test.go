package convert

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPreviewMeshEngines(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("OPENBLAS_NUM_THREADS", "64")
	common := fmt.Sprintf("--measure draft --mesh-fd 3 --max-triangles %d", CADMaxRenderTriangles)
	for _, test := range []struct {
		format, engine, args, blas string
	}{
		{"stl", "cad-stl", fmt.Sprintf("%s --max-bytes %d input", common, CADMaxSTLBytes), ""},
		{"step", "cad-mesh", "--format step --quality fine --source-colors " + common + " input", "1"},
		{"iges", "cad-mesh", "--format iges --quality fine " + common + " input", ""},
	} {
		t.Run(test.format, func(t *testing.T) {
			script := fmt.Sprintf(`#!/bin/sh
[ "$*" = '%s' ] || exit 64
[ "$OPENBLAS_NUM_THREADS" = '%s' ] || exit 64
printf 'mesh' >&3
echo 'CADVERDICT {"stage":"mesh","verdict":"ok","triangles":1}'
`, test.args, test.blas)
			if err := os.WriteFile(filepath.Join(dir, test.engine), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			opts := CADOpts{Quality: "fine"}
			if test.format == "step" {
				opts.Color = CADColorSource
			}
			mesh, err := newRenderMesh(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer mesh.Close()
			v, err := (CADConverter{}).previewMeshStage(t.Context(), dir, test.format, "input", opts, "draft", mesh)
			if err != nil || v.Triangles != 1 {
				t.Fatalf("got %+v, %v", v, err)
			}
			var buf [4]byte
			if _, err := mesh.ReadAt(buf[:], 0); err != nil || string(buf[:]) != "mesh" {
				t.Fatalf("inherited mesh descriptor: %q, %v", buf, err)
			}
		})
	}
}

func TestSTLFailureDoesNotRetryWithCADMesh(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
echo 'CADVERDICT {"stage":"mesh","verdict":"unreadable","reason":"stl_malformed"}'
exit 2
`
	if err := os.WriteFile(filepath.Join(dir, "cad-stl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	mesh, err := newRenderMesh(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mesh.Close()
	v, err := (CADConverter{}).previewMeshStage(t.Context(), dir, "stl", "bad.stl", CADOpts{}, "draft", mesh)
	if !errors.Is(err, ErrCADUnreadable) || v.Reason != "stl_malformed" {
		t.Fatalf("got %+v, %v", v, err)
	}
}
