package convert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSurfaceOptionsReachRenderer(t *testing.T) {
	dir := t.TempDir()
	const renderer = `#!/bin/sh
while [ "$#" -gt 2 ]; do
  case "$1" in
    --render-mode) mode=$2 ;;
    --material) material=$2 ;;
    --color) color=$2 ;;
    --finish) finish=$2 ;;
  esac
  shift 2
done
printf '%s %s %s %s' "$mode" "$material" "$color" "$finish" > "$2"
printf '%s\n' 'CADVERDICT {"stage":"render","verdict":"ok","view":"iso","size":1280,"background":"opaque","projection":[[1,0,0,0.5],[0,0,-1,0.5]]}'
`
	if err := os.WriteFile(filepath.Join(dir, "cad-render"), []byte(renderer), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, tc := range []struct{ name, options, want string }{
		{"default", `{}`, "technical steel natural bare"},
		{"quality only", `{"quality":"fine"}`, "technical steel natural bare"},
		{"explicit default metal", `{"material":"steel"}`, "realistic steel natural bare"},
		{"STEP colors", `{"color":"source"}`, "realistic steel source bare"},
		{"color only", `{"color":"blue"}`, "realistic steel blue bare"},
		{"finish only", `{"finish":"bare"}`, "realistic steel natural bare"},
		{"explicit realistic", `{"render_mode":"realistic"}`, "realistic steel natural bare"},
		{"explicit technical", `{"render_mode":"technical","material":"aluminum","color":"blue","finish":"anodized"}`, "technical aluminum blue anodized"},
		{"brushed steel", `{"finish":"brushed"}`, "realistic steel natural brushed"},
		{"blasted copper", `{"material":"copper","finish":"sandblasted","render_mode":"technical"}`, "technical copper natural sandblasted"},
		{"polished", `{"material":"copper","finish":"polished"}`, "realistic copper natural polished"},
		{"anodized", `{"material":"aluminum","color":"blue","finish":"anodized"}`, "realistic aluminum blue anodized"},
		{"powder coat", `{"material":"steel","color":"black","finish":"matte_powder_coat"}`, "realistic steel black matte_powder_coat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := ParseCADOpts([]byte(tc.options))
			if err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(dir, "out.png")
			if _, err := (CADRenderConverter{}).renderStage(t.Context(), dir, cadRenderSource{path: "mesh.stl"}, output, opts.Resolved()); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(output)
			if err != nil || string(got) != tc.want {
				t.Fatalf("renderer got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestSurfaceOptionsApplyOnlyToModelRenders(t *testing.T) {
	for key, value := range map[string]string{"render_mode": "technical", "material": "steel", "color": "natural", "finish": "bare"} {
		opts, err := CADOptsFromMap(map[string]any{key: value})
		if err != nil {
			t.Fatal(err)
		}
		for _, pair := range (CADRenderConverter{}).Pairs() {
			if err := ValidateCADApplicability(EngineCAD, OperationRender, pair.From, pair.To, opts); err != nil {
				t.Errorf("%s render with %s: %v", pair.From, key, err)
			}
		}
		for _, format := range []string{"dxf", "dwg"} {
			if err := ValidateCADApplicability(EngineCAD, OperationRender, format, "png", opts); err == nil {
				t.Errorf("%s render accepted %s", format, key)
			}
		}
		if err := ValidateCADApplicability(EngineCAD, OperationConvert, "step", "stl", opts); err == nil {
			t.Errorf("mesh conversion accepted %s", key)
		}
		for _, invalid := range []any{"", "unknown", []string{value}, nil} {
			_, err := CADOptsFromMap(map[string]any{key: invalid})
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("%s = %#v: %v", key, invalid, err)
			}
		}
	}
}

func TestSourceColorRequiresSTEP(t *testing.T) {
	o, err := ParseCADOpts([]byte(`{"color":"source"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"step", "stp", "stl", "iges", "dxf", "dwg"} {
		err := ValidateCADApplicability(EngineCAD, OperationRender, format, "png", o)
		if (err == nil) != (format == "step" || format == "stp") {
			t.Fatalf("source %s: %v", format, err)
		}
	}
}

func TestMetalFixtureOnlyExtendsModelRenderChecks(t *testing.T) {
	base, render := cadPreflightFixtures(false), cadPreflightFixtures(true)
	if len(base) != 4 || len(render) != len(base)+1 || render[len(base)].Finish != CADFinishBrushed {
		t.Fatalf("unexpected model preflight fixtures: %+v, %+v", base, render)
	}
	for i, opts := range base {
		if opts.Finish == CADFinishBrushed || opts.Finish == CADFinishSandblasted || render[i].Finish != opts.Finish {
			t.Fatalf("unexpected baseline fixture %d: %+v", i, opts)
		}
	}
}
