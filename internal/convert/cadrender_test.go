package convert

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenderStageRequiresProjectionForDimensions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, tt := range []struct {
		name       string
		projection string
		dimensions bool
		reject     bool
	}{
		{"plain PNG", "", false, false},
		{"plain PNG ignores malformed projection", "[[1e999]]", false, false},
		{"missing", "", true, true},
		{"null", "null", true, true},
		{"short row", "[[1,0,0,0.5],[0,0,-1]]", true, true},
		{"extra row", "[[1,0,0,0.5],[0,0,-1,0.5],[]]", true, true},
		{"null coefficient", "[[1,null,0,0.5],[0,0,-1,0.5]]", true, true},
		{"overflow", "[[1e999,0,0,0.5],[0,0,-1,0.5]]", true, true},
		{"collapsed", "[[0,0,0,0.5],[0,0,0,0.5]]", true, true},
		{"skewed", "[[1,0,0,0.5],[1,0,0,0.5]]", true, true},
		{"uneven scale", "[[1,0,0,0.5],[0,0,-2,0.5]]", true, true},
		{"translated offscreen", "[[1,0,0,1.5],[0,0,-1,0.5]]", true, true},
		{"rotated", "[[0,1,0,0.45],[1,0,0,0.5]]", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			verdict := `CADVERDICT {"stage":"render","verdict":"ok","view":"iso","size":1280,"background":"opaque"`
			if tt.projection != "" {
				verdict += `,"projection":` + tt.projection
			}
			script := "#!/bin/sh\nprintf '%s\\n' '" + verdict + "}'\n"
			if err := os.WriteFile(filepath.Join(dir, "cad-render"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			opts := CADOpts{Dimensions: &tt.dimensions}.Resolved()
			p, err := (CADRenderConverter{}).renderStage(t.Context(), dir, cadRenderSource{path: "mesh.stl"}, filepath.Join(dir, "out.png"), opts)
			if tt.reject && !errors.Is(err, ErrCADRenderRejected) || !tt.reject && err != nil {
				t.Fatalf("renderStage error = %v, want rejection = %t", err, tt.reject)
			}
			if !tt.reject && tt.dimensions && p != (cadProjection{{0, 1, 0, 0.45}, {1, 0, 0, 0.5}}) {
				t.Fatalf("renderer projection changed to %v", p)
			}
		})
	}
}
