package convert

import "testing"

func TestSheetUnits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                 string
		draft                cadMeasureDraft
		assume, unit, source string
		factor               float64
	}{
		{"IGES declared inches without factor", cadMeasureDraft{Format: "iges", DeclaredUnit: "inch"}, "", "inch", "declared", 1},
		{"unknown declaration", cadMeasureDraft{Format: "iges", DeclaredUnitRaw: "flag 25"}, "", "unspecified", "none", 1},
		{"unrecognised name", cadMeasureDraft{Format: "step", DeclaredUnit: "other"}, "", "unspecified", "none", 1},
		{"no declaration", cadMeasureDraft{Format: "step"}, "", "mm", "default_assumed", 1},
		{"STL inches", cadMeasureDraft{Format: "stl"}, "inch", "inch", "client_assumed", 25.4},
		{"STL default", cadMeasureDraft{Format: "stl"}, "", "mm", "default_assumed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unit, source, factor := sheetUnits(tc.draft, tc.assume)
			if unit != tc.unit || source != tc.source || factor != tc.factor {
				t.Fatalf("got %s %s %g", unit, source, factor)
			}
		})
	}
}
