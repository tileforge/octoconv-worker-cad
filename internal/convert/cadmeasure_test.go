package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

func floatPtr(v float64) *float64 { return &v }

func intPtr(v int) *int { return &v }

func writeDraft(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "measure.json")
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readMeasurementSidecar(t *testing.T, draft cadMeasureDraft) measurements.Document {
	t.Helper()
	doc, err := buildCADMeasurements(draft, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	got, err := measurements.Validate(raw)
	if err != nil {
		t.Fatalf("invalid sidecar %s: %v", raw, err)
	}
	return got
}

func TestCADMeasurementsReportStockInCubicDocumentUnits(t *testing.T) {
	t.Parallel()

	doc := readMeasurementSidecar(t, cadMeasureDraft{
		Format:        measurements.FormatSTEP,
		DeclaredUnit:  measurements.UnitCM,
		AppliedFactor: floatPtr(10),
		BBox:          measurements.BBox{Min: []float64{-10, 20, -30}, Max: []float64{5, 40, 0}},
		Solids:        intPtr(1),
		ClosedSolids:  intPtr(1),
		Volume:        floatPtr(3000),
		Area:          floatPtr(1000),
	})
	if v := doc.BilletVolume; v == nil || *v != 9 {
		t.Fatalf("billet_volume = %s, want 9 cm³", factorWord(v))
	}
	if v := doc.MaterialUtilization; v == nil || *v != 1.0/3 {
		t.Fatalf("material_utilization = %s, want 1/3", factorWord(v))
	}
}

func TestCADMeasurementsOmitUtilizationForPartialVolume(t *testing.T) {
	t.Parallel()

	doc := readMeasurementSidecar(t, cadMeasureDraft{
		Format:       measurements.FormatIGES,
		BBox:         measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, 2, 3}},
		Solids:       intPtr(2),
		ClosedSolids: intPtr(1),
		Volume:       floatPtr(3),
		Area:         floatPtr(10),
	})
	if v := doc.Volume; v == nil || *v != 3 {
		t.Fatal("expected to retain the volume of the closed solid")
	}
	if v := doc.BilletVolume; v == nil || *v != 6 {
		t.Fatal("expected to retain the overall billet volume")
	}
	if doc.MaterialUtilization != nil {
		t.Fatal("partial volume must not count as utilization of the whole billet")
	}
}

func TestCADMeasurementsOmitUnavailableStockFields(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		depth      float64
		volume     *float64
		reason     string
		findings   []string
		wantBillet bool
		wantRatio  bool
	}{
		{name: "flat mesh", reason: measurements.ReasonSTLNotWatertight},
		{name: "open mesh", depth: 2, reason: measurements.ReasonSTLNotWatertight, wantBillet: true},
		{name: "invalid solid", depth: 2, reason: measurements.ReasonInvalidSolid, wantBillet: true},
		{
			name: "unreliable mesh volume", depth: 2, volume: floatPtr(1),
			findings: []string{measurements.FindingSTLUnoriented}, wantBillet: true,
		},
		{name: "overlapping shells", depth: 2, volume: floatPtr(3), wantBillet: true},
		{name: "roundoff", depth: 2, volume: floatPtr(2.000000001), wantBillet: true, wantRatio: true},
		{name: "underflowed fraction", depth: 2, volume: floatPtr(math.SmallestNonzeroFloat64), wantBillet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := cadMeasureDraft{
				Format:       measurements.FormatSTL,
				BBox:         measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, 1, tc.depth}},
				Volume:       tc.volume,
				NullReason:   tc.reason,
				MeshFindings: tc.findings,
			}
			if tc.volume != nil {
				draft.Area = floatPtr(10)
			}
			doc := readMeasurementSidecar(t, draft)
			if doc.Unit != measurements.UnitUnspecified || doc.UnitSource != measurements.SourceNone {
				t.Fatalf("unexpected unit %s from %s", doc.Unit, doc.UnitSource)
			}
			hasBillet := doc.BilletVolume != nil
			hasRatio := doc.MaterialUtilization != nil
			if hasBillet != tc.wantBillet || hasRatio != tc.wantRatio {
				t.Fatalf("unexpected stock fields: billet present %t, utilization present %t", hasBillet, hasRatio)
			}
			if v := doc.BilletVolume; v != nil && *v != 2 {
				t.Fatalf("billet_volume = %g, want 2", *v)
			}
			if v := doc.MaterialUtilization; v != nil && *v != 1 {
				t.Fatalf("material_utilization = %g, want 1", *v)
			}
		})
	}
}

func TestDraftKeepsSkipCountsAndScalesSolidBoxes(t *testing.T) {
	dxf := writeDraft(t, `{
		"format":"dxf","declared_unit":"mm","declared_unit_raw":"","applied_factor":1,
		"bbox":{"min":[0,0],"max":[4,5]},
		"solids":null,"closed_solids":null,"volume":null,"area":null,
		"null_reason":"not_applicable_2d","triangles":0,
		"skipped":{"IMAGE":2,"PROXY:ACAD_PROXY_ENTITY":1}
	}`)
	parsed, err := parseCADMeasureDraft(dxf)
	if err != nil {
		t.Fatalf("parse dxf: %v", err)
	}
	doc, err := buildCADMeasurements(parsed, "")
	if err != nil {
		t.Fatalf("build dxf: %v", err)
	}
	if doc.BilletVolume != nil || doc.MaterialUtilization != nil {
		t.Fatal("drawing includes 3D stock measurements")
	}
	if doc.Skipped["IMAGE"] != 2 || doc.Skipped["PROXY:ACAD_PROXY_ENTITY"] != 1 || len(doc.Skipped) != 2 {
		t.Fatalf("skipped = %v", doc.Skipped)
	}
	parsed.Skipped["IMAGE"] = 9
	if doc.Skipped["IMAGE"] != 2 {
		t.Fatalf("document skipped shares the draft map: %v", doc.Skipped)
	}

	factor := 25.4
	step := cadMeasureDraft{
		Format: measurements.FormatSTEP, DeclaredUnit: measurements.UnitInch, AppliedFactor: &factor,
		BBox:         measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{factor, factor, factor}},
		Solids:       intPtr(1),
		ClosedSolids: intPtr(1),
		Volume:       floatPtr(factor * factor * factor),
		Area:         floatPtr(factor * factor),
		Triangles:    12,
		Bodies: []cadMeasureBody{{
			BBox: measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{factor, factor / 2, factor}},
		}},
	}
	doc, err = buildCADMeasurements(step, "")
	if err != nil {
		t.Fatalf("build step: %v", err)
	}
	if doc.Unit != measurements.UnitInch || doc.UnitSource != measurements.SourceDeclared {
		t.Fatalf("unit %s %s", doc.Unit, doc.UnitSource)
	}
	if len(doc.Bodies) != 1 || math.Abs(doc.Bodies[0].BBox.Max[1]-0.5) > 1e-9 || math.Abs(doc.BBox.Max[0]-1) > 1e-9 {
		t.Fatalf("scaled boxes document %v body %v", doc.BBox, doc.Bodies)
	}
	if doc.Volume == nil || doc.Area == nil || math.Abs(*doc.Volume-1) > 1e-9 || math.Abs(*doc.Area-1) > 1e-9 {
		t.Fatalf("scaled volume %v area %v", doc.Volume, doc.Area)
	}

	old := step
	old.Bodies = nil
	if _, err := buildCADMeasurements(old, ""); err != nil {
		t.Fatalf("step draft without bodies: %v", err)
	}
}

func TestDraftRejectsTheNewFieldsOnTheWrongFormat(t *testing.T) {
	one := 1.0
	body := []cadMeasureBody{{BBox: measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, 1, 1}}}}
	dxf := cadMeasureDraft{
		Format: measurements.FormatDXF, DeclaredUnit: measurements.UnitMM, AppliedFactor: &one,
		BBox:       measurements.BBox{Min: []float64{0, 0}, Max: []float64{1, 1}},
		NullReason: measurements.ReasonNotApplicable2D,
		Bodies:     body,
	}
	if _, err := buildCADMeasurements(dxf, ""); !errors.Is(err, ErrCADMeasure) {
		t.Fatalf("dxf bodies: %v", err)
	}

	step := cadMeasureDraft{
		Format: measurements.FormatSTEP, DeclaredUnit: measurements.UnitMM, AppliedFactor: &one,
		BBox:         measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, 1, 1}},
		Solids:       intPtr(1),
		ClosedSolids: intPtr(1),
		Volume:       floatPtr(1),
		Area:         floatPtr(1),
		Skipped:      map[string]int{"IMAGE": 1},
	}
	if _, err := buildCADMeasurements(step, ""); !errors.Is(err, ErrCADMeasure) {
		t.Fatalf("step skipped: %v", err)
	}

	stl := cadMeasureDraft{
		Format: measurements.FormatSTL, AppliedFactor: &one,
		BBox:   measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, 1, 1}},
		Volume: floatPtr(1),
		Area:   floatPtr(1),
		Bodies: body,
	}
	if _, err := buildCADMeasurements(stl, ""); !errors.Is(err, ErrCADMeasure) {
		t.Fatalf("stl bodies: %v", err)
	}

	empty := dxf
	empty.Bodies = nil
	empty.Skipped = map[string]int{}
	doc, err := buildCADMeasurements(empty, "")
	if err != nil || doc.Skipped != nil {
		t.Fatalf("empty skipped = %v, err %v", doc.Skipped, err)
	}

	nan := math.NaN()
	bad := step
	bad.Skipped = nil
	bad.Bodies = []cadMeasureBody{{BBox: measurements.BBox{Min: []float64{nan, 0, 0}, Max: []float64{1, 1, 1}}}}
	if err := bad.checkFinite(); err == nil || !errors.Is(err, ErrCADMeasure) {
		t.Fatalf("non-finite body: %v", err)
	}
}

func TestDraftAcceptsTwoThousandSolidBoxes(t *testing.T) {
	const solids = 2000
	corner := measurements.MaxAbsCoordinate
	box := measurements.BBox{
		Min: []float64{-corner, -corner, -corner},
		Max: []float64{corner, corner, corner},
	}
	bodies := make([]cadMeasureBody, solids)
	for i := range bodies {
		bodies[i].BBox = box
	}
	one := 1.0
	raw, err := json.Marshal(cadMeasureDraft{
		Format:          measurements.FormatSTEP,
		DeclaredUnit:    measurements.UnitMM,
		DeclaredUnitRaw: "mm",
		AppliedFactor:   &one,
		BBox:            box,
		Solids:          intPtr(solids),
		ClosedSolids:    intPtr(solids),
		Volume:          floatPtr(1),
		Area:            floatPtr(1),
		Triangles:       solids * 12,
		Bodies:          bodies,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= 64<<10 {
		t.Fatalf("draft is %d bytes, the previous 64 KiB budget still fits it", len(raw))
	}
	parsed, err := parseCADMeasureDraft(writeDraft(t, string(raw)))
	if err != nil {
		t.Fatalf("parse %d bytes: %v", len(raw), err)
	}
	doc, err := buildCADMeasurements(parsed, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Bodies) != solids {
		t.Fatalf("bodies = %d", len(doc.Bodies))
	}
	if err := doc.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDraftRejectsOneBytePastTheBudget(t *testing.T) {
	raw := strings.Repeat("x", cadMeasureDraftMaxBytes+1)
	_, err := parseCADMeasureDraft(writeDraft(t, raw))
	want := fmt.Sprintf("draft is larger than %d bytes", cadMeasureDraftMaxBytes)
	if err == nil || !errors.Is(err, ErrCADMeasure) || !strings.Contains(err.Error(), want) {
		t.Fatalf("oversize: %v", err)
	}
}

func TestDraftRejectsAnUnknownField(t *testing.T) {
	path := writeDraft(t, `{
		"format":"dxf","declared_unit":"mm","declared_unit_raw":"","applied_factor":1,
		"bbox":{"min":[0,0],"max":[1,1]},
		"solids":null,"closed_solids":null,"volume":null,"area":null,
		"null_reason":"not_applicable_2d","triangles":0,"edges":[]
	}`)
	if _, err := parseCADMeasureDraft(path); err == nil || !errors.Is(err, ErrCADMeasure) {
		t.Fatalf("unknown field: %v", err)
	}
}
