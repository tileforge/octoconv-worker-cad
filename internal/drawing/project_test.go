package drawing

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"math"
	"testing"
)

func box() Model {
	p := []Point{{0, 0, 0}, {50, 0, 0}, {50, 30, 0}, {0, 30, 0}, {0, 0, 20}, {50, 0, 20}, {50, 30, 20}, {0, 30, 20}}
	m := Model{Format: "step", Unit: "mm", UnitSource: "declared", Dimensions: Point{50, 30, 20}}
	for _, f := range [][4]int{{0, 3, 2, 1}, {4, 5, 6, 7}, {0, 1, 5, 4}, {1, 2, 6, 5}, {2, 3, 7, 6}, {3, 0, 4, 7}} {
		m.Faces = append(m.Faces, Triangle{p[f[0]], p[f[1]], p[f[2]]}, Triangle{p[f[0]], p[f[2]], p[f[3]]})
	}
	return m
}

func TestOcclusion(t *testing.T) {
	t.Parallel()
	tri := Triangle{{0, 0, 0}, {2, 0, 0}, {0, 2, 0}}
	for _, tc := range []struct {
		name    string
		z       float64
		blocked bool
	}{
		{"behind", -1, true}, {"front", 1, false}, {"coplanar", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, blocked := occlusion(Point{-1, 1, tc.z}, Point{3, 1, tc.z}, tri)
			if blocked != tc.blocked || blocked && (math.Abs(r.lo-.25) > 1e-8 || math.Abs(r.hi-.5) > 1e-8) {
				t.Fatalf("%v %v", r, blocked)
			}
		})
	}
}

func TestBoxSuppressesInternalEdges(t *testing.T) {
	t.Parallel()
	m, _, err := normalize(box())
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range bases {
		v, err := m.project(t.Context(), b, true)
		if err != nil {
			t.Fatal(err)
		}
		if i < 3 && len(v.solid) != 4 {
			t.Fatalf("view %d: %d visible edges", i, len(v.solid))
		}
		if i == 3 && (len(v.solid) != 9 || len(v.hidden) != 3) {
			t.Fatal("isometric", len(v.solid), len(v.hidden))
		}
	}
}

func TestSheet(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, projection, paper string
		third                   bool
	}{
		{"first", "first_angle", "a3", false}, {"third", "third_angle", "a4", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Sheet: tc.paper, Projection: tc.projection, Hidden: true}
			svg, raw, err := Sheet(t.Context(), box(), opts, "svg")
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				XMLName xml.Name `xml:"svg"`
				Width   string   `xml:"width,attr"`
			}
			if err := xml.Unmarshal(svg, &doc); err != nil {
				t.Fatal(err)
			}
			var r report
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			if r.Dimensions != box().Dimensions || len(r.Views) != 4 || r.Views[3].Hidden != 0 ||
				(r.Paper[0] == 297) != tc.third || doc.Width != labelMM(r.Paper[0])+"mm" {
				t.Fatal(r)
			}
			f, right, top := r.Views[0].Center, r.Views[1].Center, r.Views[2].Center
			if (right[0] > f[0]) != tc.third || (top[1] < f[1]) != tc.third || f[0] != top[0] || right[1] != f[1] {
				t.Fatal(r.Views)
			}
			pdf, info, err := Sheet(t.Context(), box(), opts, "pdf")
			if err != nil || !bytes.Equal(raw, info) || !bytes.HasPrefix(pdf, []byte("%PDF-")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
				t.Fatal(err)
			}
		})
	}
}

func TestSheetLimits(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Sheet(ctx, box(), Options{}, "svg"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, _, err := Sheet(t.Context(), Model{}, Options{}, "pdf"); !errors.Is(err, ErrEmpty) {
		t.Fatal(err)
	}
	if _, _, err := Sheet(t.Context(), Model{Faces: make([]Triangle, MaxTriangles+1)}, Options{}, "pdf"); !errors.Is(err, ErrComplex) {
		t.Fatal(err)
	}
}

func TestSheetSourceUnitNote(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source, unit, expected string }{
		{"declared", "declared", "inch", "SOURCE UNIT    /    INCH"},
		{"unknown", "none", "unspecified", "SOURCE UNIT UNKNOWN"},
		{"assumed", "default_assumed", "mm", "SOURCE UNIT ASSUMED    /    MM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := box()
			m.Format, m.Unit, m.UnitSource = "iges", tc.unit, tc.source
			svg, _, err := Sheet(t.Context(), m, Options{Sheet: "a4", Projection: "first_angle"}, "svg")
			if err != nil || !bytes.Contains(svg, []byte(tc.expected)) {
				t.Fatalf("missing %s: %v", tc.expected, err)
			}
		})
	}
}
