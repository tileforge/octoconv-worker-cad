package measurements_test

import (
	"errors"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

func TestValidateStockMetrics(t *testing.T) {
	t.Parallel()

	const solid = `"format":"stl","bbox":{"min":[0,0,0],"max":[1,2,3]},"volume":3,"area":10`
	const partial = `"format":"step","bbox":{"min":[0,0,0],"max":[1,2,3]},
		"solids":2,"closed_solids":1,"volume":3,"area":10,"billet_volume":6`
	const open = `"format":"stl","bbox":{"min":[0,0,0],"max":[1,2,3]},
		"volume":null,"volume_null_reason":"stl_not_watertight","area":null,"area_null_reason":"stl_not_watertight"`
	const drawing = `"format":"dxf","bbox":{"min":[0,0],"max":[1,2]},
		"volume":null,"volume_null_reason":"not_applicable_2d","area":null,"area_null_reason":"not_applicable_2d"`
	for _, tc := range []struct {
		name   string
		fields string
		valid  bool
	}{
		{name: "legacy", fields: solid, valid: true},
		{name: "both", fields: solid + `,"billet_volume":6,"material_utilization":0.5`, valid: true},
		{name: "partial volume", fields: partial, valid: true},
		{name: "partial utilization", fields: partial + `,"material_utilization":0.5`},
		{name: "open", fields: open + `,"billet_volume":6`, valid: true},
		{name: "null billet", fields: solid + `,"billet_volume":null`},
		{name: "null fraction", fields: solid + `,"billet_volume":6,"material_utilization":null`},
		{name: "2D billet", fields: drawing + `,"billet_volume":6`},
		{name: "wrong billet", fields: solid + `,"billet_volume":7`},
		{name: "wrong fraction", fields: solid + `,"billet_volume":6,"material_utilization":0.6`},
		{name: "missing billet", fields: solid + `,"material_utilization":0.5`},
		{name: "missing volume", fields: open + `,"billet_volume":6,"material_utilization":0.5`},
		{name: "unknown field", fields: solid + `,"stock":6`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"schema":"octoconv.measurements/v1","unit":"unspecified","unit_source":"none",` + tc.fields + "}"
			_, err := measurements.Validate([]byte(raw))
			if tc.valid && err != nil {
				t.Fatal(err)
			}
			if !tc.valid && !errors.Is(err, measurements.ErrInvalid) {
				t.Fatalf("got %v, want invalid measurements", err)
			}
		})
	}
}
