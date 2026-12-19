package convert

import (
	"encoding/json"
	"testing"
)

func TestProgressiveOption(t *testing.T) {
	for _, raw := range []string{`{}`, `{"progressive":false}`} {
		o, err := ParseCADOpts([]byte(raw))
		normalized, _ := json.Marshal(o)
		if err != nil || o.Progressive || string(normalized) != "{}" {
			t.Fatalf("default changed: %s %v", normalized, err)
		}
	}
	for _, raw := range []string{`{"progressive":0}`, `{"progressive":null}`, `{"progressive":"true"}`} {
		if _, err := ParseCADOpts([]byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	opts, err := ParseCADOpts([]byte(`{"progressive":true}`))
	if err != nil || !opts.Progressive || opts.Resolved().RenderMode != "technical" {
		t.Fatalf("unexpected options: %+v %v", opts, err)
	}
	for _, source := range []string{"step", "iges", "stl", "dwg", "dxf"} {
		err := ValidateCADApplicability(EngineCAD, OperationRender, source, "png", opts)
		want := source == "step" || source == "iges" || source == "stl"
		if (err == nil) != want {
			t.Fatalf("%s: %v", source, err)
		}
	}
	if ValidateCADApplicability(EngineCAD, OperationConvert, "step", "stl", opts) == nil {
		t.Error("progressive STL export accepted")
	}
}
