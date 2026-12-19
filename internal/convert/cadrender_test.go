package convert

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestCADRenderThreadBudget(t *testing.T) {
	for _, tc := range []struct {
		cpus      int
		mesa, vtk string
	}{
		{1, "1", "1"},
		{2, "2", "2"},
		{5, "5", "4"},
		{64, "6", "4"},
	} {
		env := cadRenderThreads(tc.cpus)
		for _, want := range []string{"LP_NUM_THREADS=" + tc.mesa, "VTK_SMP_MAX_THREADS=" + tc.vtk,
			"VTK_SMP_BACKEND_IN_USE=STDThread", "OPENBLAS_NUM_THREADS=1"} {
			if !slices.Contains(env, want) {
				t.Errorf("%d CPUs: missing %q in %v", tc.cpus, want, env)
			}
		}
	}
}

func TestCADRenderThreadSettingsStayLocal(t *testing.T) {
	t.Setenv("OPENBLAS_NUM_THREADS", "32")
	t.Setenv("LP_NUM_THREADS", "32")
	c := CADConverter{}
	render, err := c.cadStage(t.TempDir(), cadRenderReadOnly, cadRenderEngines)
	if err != nil {
		t.Fatal(err)
	}
	mesh, err := c.cadStage(t.TempDir(), cadMeshReadOnly, cadMeshEngines)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range cadRenderThreads(min(runtime.NumCPU(), runtime.GOMAXPROCS(0))) {
		if !slices.Contains(render.env, setting) {
			t.Errorf("renderer missing %q", setting)
		}
	}
	if !slices.Contains(mesh.env, "LP_NUM_THREADS=2") || slices.Contains(mesh.env, "OPENBLAS_NUM_THREADS=1") {
		t.Error("render settings changed the mesh stage")
	}
}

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
			if !tt.reject && tt.dimensions && p.projection != (cadProjection{{0, 1, 0, 0.45}, {1, 0, 0, 0.5}}) {
				t.Fatalf("renderer projection changed to %v", p)
			}
		})
	}
}

func TestRenderStageChecksSelectedView(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, tc := range []struct {
		request, reported string
		reject            bool
	}{
		{"auto", "top", false},
		{"auto", "iso", false},
		{"auto", "auto", true},
		{"auto", "diagonal", true},
		{"auto", "", true},
		{"front", "top", true},
	} {
		t.Run(tc.request+"-"+tc.reported, func(t *testing.T) {
			verdict := `CADVERDICT {"stage":"render","verdict":"ok","view":"` + tc.reported + `","size":1280,"background":"opaque","projection":[[1,0,0,0.5],[0,1,0,0.5]]}`
			script := "#!/bin/sh\nprintf '%s\\n' '" + verdict + "'\n"
			if err := os.WriteFile(filepath.Join(dir, "cad-render"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			o, err := ParseCADOpts([]byte(`{"view":"` + tc.request + `"}`))
			if err != nil {
				t.Fatal(err)
			}
			result, err := (CADRenderConverter{}).renderStage(t.Context(), dir, cadRenderSource{path: "mesh.stl"}, filepath.Join(dir, "out.png"), o.Resolved())
			if tc.reject {
				if !errors.Is(err, ErrCADRenderRejected) {
					t.Fatalf("expected rejection, got %v", err)
				}
			} else if err != nil || result.view != tc.reported {
				t.Fatalf("camera %+v, error %v", result, err)
			}
		})
	}
}
