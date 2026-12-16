package convert

import (
	"fmt"
	"strings"
	"testing"
)

func TestCADBodySurfaces(t *testing.T) {
	o, err := ParseCADOpts([]byte(`{"body_surfaces":[{"body":3,"material":"copper"},{"body":0,"finish":"anodized","color":"blue"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if o.Resolved().RenderMode != "realistic" || len(o.BodySurfaces) != 2 || o.BodySurfaces[0].Body != 3 || o.BodySurfaces[1].Color != "blue" {
		t.Fatalf("parsed %+v", o)
	}
	for _, format := range []string{"step", "iges", "stl", "dwg"} {
		err := ValidateCADApplicability(EngineCAD, OperationRender, format, "png", o)
		if (err == nil) != (format == "step" || format == "iges") {
			t.Fatalf("%s: %v", format, err)
		}
	}
	o.BodySurfaces[1].Color = CADColorSource
	if ValidateCADApplicability(EngineCAD, OperationRender, "iges", "png", o) == nil {
		t.Fatal("IGES accepted source colors")
	}
	if ValidateCADApplicability(EngineCAD, OperationConvert, "step", "stl", o) == nil {
		t.Fatal("STL export accepted surfaces")
	}
}

func TestCADBodySurfaceValidation(t *testing.T) {
	for _, v := range []string{`null`, `[]`, `[null]`, `[{"body":0}]`, `[{"color":"blue"}]`,
		`[{"body":-1,"color":"blue"}]`, `[{"body":1.5,"color":"blue"}]`, `[{"body":0,"color":"red"}]`,
		`[{"body":0,"material":null}]`, `[{"body":0,"view":"top"}]`, `[{"body":1,"body":0,"finish":"polished"}]`,
		`[{"body":1,"material":"steel"},{"body":1,"color":"blue"}]`} {
		if _, err := ParseCADOpts([]byte(`{"body_surfaces":` + v + `}`)); err == nil {
			t.Fatalf("accepted %s", v)
		}
	}
	var items []string
	for i := 0; i <= CADMaxBodySurfaces; i++ {
		items = append(items, fmt.Sprintf(`{"body":%d,"color":"black"}`, i))
	}
	for _, n := range []int{CADMaxBodySurfaces, CADMaxBodySurfaces + 1} {
		_, err := ParseCADOpts([]byte(`{"body_surfaces":[` + strings.Join(items[:n], ",") + `]}`))
		if (err == nil) != (n == CADMaxBodySurfaces) {
			t.Fatalf("%d overrides: %v", n, err)
		}
	}
}
