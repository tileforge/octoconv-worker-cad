package convert

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

func cadDimensionImage(src image.Image, mesh stlBounds, doc measurements.Document, opts CADOpts, factor float64, projection cadProjection) (image.Image, error) {
	layout, err := newCADDimensionLayout(doc, opts)
	if err != nil {
		return nil, err
	}
	return layout.annotate(src, mesh, doc, opts, factor, projection)
}

func TestDimensionCoverageUsesOnlyFittedTechnicalViews(t *testing.T) {
	const size = 1280
	mesh := stlBounds{Max: [3]float64{1, 0.5, 0.25}}
	layout := &cadDimensionLayout{size: size, titleBottom: 90, textSize: 32, technical: true}
	n := int(math.Floor(layout.fit()[0] / 0.88))
	scale := float64(n) * 0.88 / size
	cam := cadCamera{view: CADViewIso, projection: cadProjection{{scale, 0, 0, 0.5}, {0, scale, 0, 0.5}}}
	if got := layout.viewport(cam, mesh, size); got != n {
		t.Fatalf("expected %d, got %d", n, got)
	}
	for _, fraction := range []float64{0.1, 1.1} {
		other := cam
		other.projection[0][0] *= fraction
		other.projection[1][1] *= fraction
		if got := layout.viewport(other, mesh, size); got != size {
			t.Fatalf("unmatched projection changed coverage to %d", got)
		}
	}
	layout.technical = false
	if layout.viewport(cam, mesh, size) != size || (*cadDimensionLayout)(nil).viewport(cam, mesh, size) != size {
		t.Fatal("modified a realistic or unannotated frame")
	}
}

func TestTechnicalFramePreservesPixels(t *testing.T) {
	t.Parallel()
	for _, size := range []int{256, 513, 1280, 2048} {
		mesh := stlBounds{Max: [3]float64{100, 474, 145}}
		doc := measurements.Document{BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]},
			Unit: measurements.UnitMM, UnitSource: measurements.SourceClientAssumed}
		o := CADOpts{Size: &size, View: CADViewAuto, Background: CADBackgroundTr}.Resolved()
		layout, err := newCADDimensionLayout(doc, o)
		if err != nil {
			t.Fatal(err)
		}
		fit := layout.fit()
		if !layout.technical || !(fit[0] < fit[1] && fit[2] > 0) || size == 256 && len(layout.rows) != 2 {
			t.Fatalf("size %d: fit %v, title rows %d", size, fit, len(layout.rows))
		}
		// A face-on view with its width exactly at the camera limit. A tiny
		// floating-point excess must not shrink the frame by a whole pixel.
		o.View = "left"
		p := cadProjection{{0, math.Nextafter(fit[1]/float64(size)/474, math.Inf(1)), 0, 0.5},
			{0, 0, -fit[1] / float64(size) / 474, 0.5}}
		points, ok := p.project(mesh, mesh)
		frame := layout.frame(points, o.View)
		if !ok || frame.Size() != image.Pt(size, size) {
			t.Fatalf("size %d: resampled frame %v", size, frame)
		}
		src := image.NewRGBA(image.Rect(0, 0, size, size))
		x := size / 2
		marker := color.RGBA{R: 123, A: 127}
		src.SetRGBA(x, x, marker)
		dst, err := layout.annotate(src, mesh, doc, o, 1, p)
		if err != nil {
			t.Fatal(err)
		}
		at := frame.Min.Add(image.Pt(x, x))
		if dst.At(at.X, at.Y) != marker || dst.At(at.X+1, at.Y) != (color.RGBA{}) {
			t.Fatalf("size %d: shifted or blurred marker at %v", size, at)
		}
	}
}

func TestDimensionImageRejectsUnusableProjections(t *testing.T) {
	t.Parallel()
	const size = 256
	mesh := stlBounds{Max: [3]float64{10, 10, 10}}
	doc := measurements.Document{BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]}}
	opts := CADOpts{Size: new(size)}.Resolved()
	src := image.NewRGBA(image.Rect(0, 0, size, size))
	for _, tt := range []struct {
		name       string
		projection cadProjection
	}{
		{"offscreen corners", cadProjection{{0.1, 0, 0, 0.6}, {0, 0, -0.1, 0.5}}},
		{"overflow", cadProjection{{1e308, 0, 0, 0.5}, {0, 0, -1e308, 0.5}}},
		{"not a number", cadProjection{{math.NaN(), 0, 0, 0.5}, {0, 0, -0.1, 0.5}}},
		{"subpixel model", cadProjection{{1e-12, 0, 0, 0.5}, {0, 0, -1e-12, 0.5}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := cadDimensionImage(src, mesh, doc, opts, 1, tt.projection)
			if !errors.Is(err, ErrCADRenderRejected) {
				t.Fatalf("got %v, want invalid rendering rejected", err)
			}
		})
	}
}

func TestBodyDimensionsUseOffsetCamera(t *testing.T) {
	t.Parallel()
	mesh := stlBounds{Min: [3]float64{10, 20, 30}, Max: [3]float64{12, 22, 32}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]},
		Bodies: []measurements.Body{{BBox: measurements.BBox{
			Min: []float64{11, 21, 31}, Max: []float64{12, 22, 32},
		}}},
	}
	// The camera points down X with Y increasing to the right. The model
	// center lands at (40%, 60%) in a frame with a non-zero origin.
	p := cadProjection{{0, 0.3, 0, 0.4}, {0, 0, -0.3, 0.6}}
	lines := cadBodyDimensionLines(mesh, doc, p, image.Rect(10, 20, 110, 120), 1)
	if len(lines) != 2 {
		t.Fatalf("lines = %+v, want the two visible axes", lines)
	}
	nearPoint(t, lines[0].Start, cadPoint{50, 80})
	nearPoint(t, lines[0].End, cadPoint{80, 80})
	nearPoint(t, lines[1].Start, cadPoint{80, 80})
	nearPoint(t, lines[1].End, cadPoint{80, 50})
}

func TestBodyDimensionsSkipUnprojectableBoxes(t *testing.T) {
	t.Parallel()
	mesh := stlBounds{Max: [3]float64{2, 2, 2}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, 1, 1}},
		Bodies: []measurements.Body{
			// Unit conversion overflows on the hidden Y axis.
			{BBox: measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, math.MaxFloat64, 1}}},
			{BBox: measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{0.5, 0.5, 0.5}}},
		},
	}
	p := cadProjection{{0.4, 0, 0, 0.5}, {0, 0, -0.4, 0.5}}
	lines := cadBodyDimensionLines(mesh, doc, p, image.Rect(0, 0, 100, 100), 2)
	if len(lines) != 2 || lines[0].Value != "0.5" || lines[1].Value != "0.5" {
		t.Fatalf("lines = %+v, want only the valid body's labels", lines)
	}
}

// Synthetic parallel cameras keep the layout tests independent of VTK.
// Only the renderer determines the actual view and framing in production.
func testProjection(mesh stlBounds, view string) cadProjection {
	p := map[string]cadProjection{
		"front":  {{1, 0, 0}, {0, 0, -1}},
		"back":   {{-1, 0, 0}, {0, 0, -1}},
		"left":   {{0, -1, 0}, {0, 0, -1}},
		"right":  {{0, 1, 0}, {0, 0, -1}},
		"top":    {{1, 0, 0}, {0, -1, 0}},
		"bottom": {{1, 0, 0}, {0, 1, 0}},
		"iso":    {{math.Sqrt(3), math.Sqrt(3), 0}, {1, -1, -2}},
	}[view]
	var span float64
	for _, row := range p {
		var width float64
		for i, extent := range mesh.Extents() {
			width += math.Abs(row[i]) * extent
		}
		span = max(span, width)
	}
	for i := range p {
		for j := range 3 {
			p[i][j] *= 0.88 / span
		}
		p[i][3] = 0.5
	}
	return p
}

func testProjectedPoints(t *testing.T, mesh, box stlBounds, view string, frame image.Rectangle) [8]cadPoint {
	t.Helper()
	points, ok := testProjection(mesh, view).project(mesh, box)
	if !ok {
		t.Fatal("invalid projection")
	}
	return points.in(frame)
}

func TestDimensionImageFillsFrame(t *testing.T) {
	const size = 1280
	mesh := stlBounds{Max: [3]float64{80, 380, 116}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]},
		Unit: measurements.UnitMM, UnitSource: measurements.SourceDeclared,
	}
	// A contrasting strip marks the two horizontal extremes of the raw
	// camera's 88% field. Measure just that strip, excluding labels and lines.
	src := image.NewRGBA(image.Rect(0, 0, size, size))
	marker := color.RGBA{R: 255, A: 255}
	draw.Draw(src, image.Rect(77, 630, 1203, 650), image.NewUniform(marker), image.Point{}, draw.Src)
	o := CADOpts{Size: new(size), Background: CADBackgroundTr, View: CADViewIso}
	got, err := cadDimensionImage(src, mesh, doc, o, 1, testProjection(mesh, o.View))
	if err != nil {
		t.Fatal(err)
	}
	y := 0
	for y < size && got.At(size/2, y) != marker {
		y++
	}
	if y == size {
		t.Fatal("model missing")
	}
	lo, hi := size, 0
	for x := range size {
		if got.At(x, y) == marker {
			lo, hi = min(lo, x), max(hi, x+1)
		}
	}
	if width := float64(hi-lo) / size; width < 0.78 || width > 0.82 {
		t.Fatalf("model fills %.1f%% of the frame, want 78–82%%", 100*width)
	}
}

func TestDimensionImageKeepsMarginsInEveryView(t *testing.T) {
	const size = 256
	for _, spans := range [][3]float64{{500, 60, 1}, {1, 25, 300}, {64, 59, 61}} {
		mesh := stlBounds{Max: spans}
		doc := measurements.Document{
			BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]},
			Unit: measurements.UnitUnspecified, UnitSource: measurements.SourceNone,
			Bodies: []measurements.Body{
				{BBox: measurements.BBox{Min: mesh.Min[:], Max: []float64{spans[0] / 2, spans[1] / 2, spans[2] / 2}}},
				{BBox: measurements.BBox{Min: []float64{spans[0] / 2, spans[1] / 2, spans[2] / 2}, Max: mesh.Max[:]}},
			},
		}
		for view := range cadViews {
			if view == CADViewAuto {
				continue // The renderer resolves auto before annotation.
			}
			for _, bg := range []string{CADBackgroundTr, CADBackgroundOpq} {
				o := CADOpts{Size: new(size), Background: bg, View: view}
				want := color.RGBA{}
				if bg == CADBackgroundOpq {
					want = color.RGBA{R: 255, G: 255, B: 255, A: 255}
				}
				src := image.NewRGBA(image.Rect(0, 0, size, size))
				got, err := cadDimensionImage(src, mesh, doc, o, 1, testProjection(mesh, o.View))
				if err != nil {
					t.Fatal(err)
				}
				// Use a blank source to measure annotations independently of the model.
				ink := 0
				for y := range size {
					for x := range size {
						if got.At(x, y) == want {
							continue
						}
						if !image.Pt(x, y).In(src.Bounds().Inset(4)) {
							t.Fatalf("%v %s %s: annotation touches border at %d,%d", spans, view, bg, x, y)
						}
						if y > size/5 {
							ink++
						}
					}
				}
				if ink < size/2 {
					t.Fatalf("%v %s %s: missing dimension lines", spans, view, bg)
				}
			}
		}
	}
}

func TestDimensionImageWrapsAssumedUnitsAtThumbnailSize(t *testing.T) {
	const size = 256
	mesh := stlBounds{Max: [3]float64{543210.45, 65432.12, 0.005}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]},
		Unit: measurements.UnitMicrometre, UnitSource: measurements.SourceClientAssumed,
	}
	o := CADOpts{Size: new(size), Background: CADBackgroundTr, View: "front"}
	if title, unit := cadDimensionTitle(doc); title != "Size: 543210.45 × 65432.12 × 0.005" || unit != "micrometre (assumed)" {
		t.Fatalf("heading lost a hidden or subpixel dimension or unit provenance: %s %s", title, unit)
	}
	got, err := cadDimensionImage(image.NewRGBA(image.Rect(0, 0, size, size)), mesh, doc, o, 1, testProjection(mesh, o.View))
	if err != nil {
		t.Fatal(err)
	}
	// With the nearly flat model centred vertically, only the heading
	// should appear in the top fifth. Both lines need readable glyphs.
	var rows []int
	empty := true
	for y := range size / 5 {
		ink := false
		for x := range size {
			_, _, _, a := got.At(x, y).RGBA()
			if a > 0x4000 {
				ink = true
			}
		}
		if ink {
			if empty {
				rows = append(rows, 0)
			}
			rows[len(rows)-1]++
		}
		empty = !ink
	}
	if len(rows) != 2 || rows[0] < 8 || rows[1] < 8 {
		t.Fatalf("ink heights %v, want readable dimensions and unit provenance on separate lines", rows)
	}
}

func TestDimensionImageHasVisibleStrokes(t *testing.T) {
	const size = 1280
	mesh := stlBounds{Max: [3]float64{100, 100, 100}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]}, Unit: measurements.UnitMM,
	}
	o := CADOpts{Size: new(size), Background: CADBackgroundTr, View: "front"}
	got, err := cadDimensionImage(image.NewRGBA(image.Rect(0, 0, size, size)), mesh, doc, o, 1, testProjection(mesh, o.View))
	if err != nil {
		t.Fatal(err)
	}
	// Sample the bottom dimension line well clear of the centred label.
	var coverage float64
	for y := size * 3 / 4; y < size; y++ {
		r, g, b, a := got.At(size/4, y).RGBA()
		if a != 0 && max(r, g, b)*255 < a*90 {
			coverage += float64(a) / 65535
		}
	}
	if coverage < 1.8 {
		t.Fatalf("dimension line covers %.2f dark pixels at %d px", coverage, size)
	}
}

func TestDimensionImageLabelsShortBodyAtThumbnailSize(t *testing.T) {
	const size = 256
	mesh := stlBounds{Max: [3]float64{100, 50, 50}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]}, Unit: measurements.UnitMM,
		Bodies: []measurements.Body{{BBox: measurements.BBox{
			Min: []float64{49.385, 20, 24.95}, Max: []float64{50.615, 30, 25.05},
		}}},
	}
	o := CADOpts{Size: new(size), Background: CADBackgroundTr, View: "front"}
	got, err := cadDimensionImage(image.NewRGBA(image.Rect(0, 0, size, size)), mesh, doc, o, 1, testProjection(mesh, o.View))
	if err != nil {
		t.Fatal(err)
	}
	// Only the 1.23 mm width is visible in the middle of the blank image.
	// Its arrows span about 17 px and the value needs another 20 px.
	columns := 0
	for x := size / 4; x < 3*size/4; x++ {
		for y := 3 * size / 8; y < 5*size/8; y++ {
			if _, _, _, a := got.At(x, y).RGBA(); a > 0 {
				columns++
				break
			}
		}
	}
	if columns < 30 {
		t.Fatalf("short body annotation covers %d columns, want both arrows and value", columns)
	}
}

func TestDimensionImageKeepsOverallLabelsClear(t *testing.T) {
	const size = 512
	mesh := stlBounds{Max: [3]float64{100, 100, 100}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]}, Unit: measurements.UnitMM,
	}
	o := CADOpts{Size: new(size), Background: CADBackgroundOpq, View: "front"}
	render := func() image.Image {
		t.Helper()
		got, err := cadDimensionImage(image.NewRGBA(image.Rect(0, 0, size, size)), mesh, doc, o, 1, testProjection(mesh, o.View))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	overall := render()
	// A thin body shares the right edge. Its width fits in the middle of
	// the view, but a second height label would obscure the overall height.
	doc.Bodies = []measurements.Body{{BBox: measurements.BBox{
		Min: []float64{10, 0, 49}, Max: []float64{100, 100, 51},
	}}}
	withBody := render()
	changed := false
	for y := size / 3; y < 2*size/3; y++ {
		for x := range size {
			if overall.At(x, y) != withBody.At(x, y) {
				if x > size*92/100 {
					t.Fatalf("body overprinted overall label area at %d,%d", x, y)
				}
				changed = true
			}
		}
	}
	if !changed {
		t.Fatal("body width missing")
	}
}

func nearPoint(t *testing.T, got, want cadPoint) {
	t.Helper()
	for axis := range got {
		if math.Abs(got[axis]-want[axis]) > 1e-9 {
			t.Fatalf("point %v, want %v", got, want)
		}
	}
}

func TestDimensionProjectionKeepsTheOverallCorners(t *testing.T) {
	bounds := stlBounds{Min: [3]float64{0, 0, 0}, Max: [3]float64{2, 2, 2}}
	points := testProjectedPoints(t, bounds, bounds, "front", image.Rect(0, 0, 100, 100))
	nearPoint(t, points[0], cadPoint{6, 94})
	nearPoint(t, points[1], cadPoint{94, 94})
	nearPoint(t, points[4], cadPoint{6, 6})
}

func TestBodyDimensionsSitOnTheOverallCamera(t *testing.T) {
	mesh := stlBounds{Min: [3]float64{0, 0, 0}, Max: [3]float64{2, 2, 2}}
	frame := image.Rect(0, 0, 100, 100)
	overall := measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{2, 2, 2}}
	part := measurements.BBox{Min: []float64{1, 1, 1}, Max: []float64{2, 2, 2}}
	doc := measurements.Document{BBox: overall, Bodies: []measurements.Body{{BBox: part}}}
	lines := cadBodyDimensionLines(mesh, doc, testProjection(mesh, "front"), frame, 1)
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want the two visible axes", len(lines))
	}
	for _, line := range lines {
		if line.Value != "1.0" {
			t.Fatalf("value %q", line.Value)
		}
	}
	overallPoints := testProjectedPoints(t, mesh, mesh, "front", frame)
	bodyPoints := testProjectedPoints(t, mesh, stlBounds{
		Min: [3]float64{1, 1, 1}, Max: [3]float64{2, 2, 2},
	}, "front", frame)
	nearPoint(t, bodyPoints[0], cadPoint{50, 50})
	nearPoint(t, bodyPoints[7], overallPoints[7])
}

func TestBodyDimensionsUseTheDisplayUnit(t *testing.T) {
	mesh := stlBounds{Min: [3]float64{0, 0, 0}, Max: [3]float64{50.8, 50.8, 50.8}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{2, 2, 2}},
		Bodies: []measurements.Body{{BBox: measurements.BBox{
			Min: []float64{0, 0, 0}, Max: []float64{1, 1, 1},
		}}},
	}
	frame := image.Rect(0, 0, 100, 100)
	lines := cadBodyDimensionLines(mesh, doc, testProjection(mesh, "front"), frame, 25.4)
	if len(lines) != 2 || lines[0].Value != "1.0" || lines[1].Value != "1.0" {
		t.Fatalf("lines = %+v", lines)
	}
	points := testProjectedPoints(t, mesh, stlBounds{
		Min: [3]float64{0, 0, 0}, Max: [3]float64{25.4, 25.4, 25.4},
	}, "front", frame)
	if !lineOnProjectedEdge(lines[0], points) || !lineOnProjectedEdge(lines[1], points) {
		t.Fatalf("lines are not on the scaled body: %+v", lines)
	}
}

func lineOnProjectedEdge(line cadDimensionLine, points [8]cadPoint) bool {
	for corner := range points {
		for axis := range 3 {
			if corner&(1<<axis) != 0 {
				continue
			}
			if pointNear(line.Start, points[corner]) && pointNear(line.End, points[corner|(1<<axis)]) {
				return true
			}
			if pointNear(line.End, points[corner]) && pointNear(line.Start, points[corner|(1<<axis)]) {
				return true
			}
		}
	}
	return false
}

func pointNear(a, b cadPoint) bool {
	return math.Abs(a[0]-b[0]) < 1e-9 && math.Abs(a[1]-b[1]) < 1e-9
}

func TestBodyDimensionsSkipTheOverallBoxAndTheSmallest(t *testing.T) {
	overall := measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{100, 100, 100}}
	doc := measurements.Document{
		BBox:   overall,
		Bodies: []measurements.Body{{BBox: overall}},
	}
	mesh := stlBounds{Min: [3]float64{0, 0, 0}, Max: [3]float64{100, 100, 100}}
	frame := image.Rect(0, 0, 200, 200)
	if lines := cadBodyDimensionLines(mesh, doc, testProjection(mesh, "iso"), frame, 1); len(lines) != 0 {
		t.Fatalf("overall body drew %d lines", len(lines))
	}
	doc.Bodies = nil
	for i := range cadMaxBodyDimensions + 1 {
		span := float64(cadMaxBodyDimensions - i + 1)
		doc.Bodies = append(doc.Bodies, measurements.Body{BBox: measurements.BBox{
			Min: []float64{0, 0, 0}, Max: []float64{span, span, span},
		}})
	}
	lines := cadBodyDimensionLines(mesh, doc, testProjection(mesh, "iso"), frame, 1)
	seen := map[string]bool{}
	for _, line := range lines {
		seen[line.Value] = true
	}
	if seen["1.0"] {
		t.Fatalf("the smallest body was drawn: %v", seen)
	}
	if !seen[cadDimensionNumber(float64(cadMaxBodyDimensions+1))] {
		t.Fatalf("the largest body is missing: %v", seen)
	}
}

func TestBodyDimensionsKeepFarBoxesOnTheUnitFactor(t *testing.T) {
	const origin = 1000000.0
	mesh := stlBounds{
		Min: [3]float64{origin, origin, origin},
		Max: [3]float64{origin + 99.5, origin + 99.5, origin + 99.5},
	}
	doc := measurements.Document{
		BBox: measurements.BBox{
			Min: []float64{origin, origin, origin},
			Max: []float64{origin + 100, origin + 100, origin + 100},
		},
		Bodies: []measurements.Body{{BBox: measurements.BBox{
			Min: []float64{origin, origin, origin},
			Max: []float64{origin + 50, origin + 50, origin + 50},
		}}},
	}
	frame := image.Rect(0, 0, 100, 100)
	lines := cadBodyDimensionLines(mesh, doc, testProjection(mesh, "front"), frame, 1)
	points := testProjectedPoints(t, mesh, stlBounds{
		Min: [3]float64{origin, origin, origin},
		Max: [3]float64{origin + 50, origin + 50, origin + 50},
	}, "front", frame)
	if len(lines) != 2 || !lineOnProjectedEdge(lines[0], points) || !lineOnProjectedEdge(lines[1], points) {
		t.Fatalf("far body lines = %+v", lines)
	}

	smaller := measurements.BBox{
		Min: []float64{origin + 0.5, origin + 0.5, origin + 0.5},
		Max: []float64{origin + 9.5, origin + 9.5, origin + 9.5},
	}
	doc.BBox = measurements.BBox{
		Min: []float64{origin, origin, origin},
		Max: []float64{origin + 10, origin + 10, origin + 10},
	}
	doc.Bodies = []measurements.Body{{BBox: smaller}}
	mesh = stlBounds{
		Min: [3]float64{origin, origin, origin},
		Max: [3]float64{origin + 10, origin + 10, origin + 10},
	}
	if lines := cadBodyDimensionLines(mesh, doc, testProjection(mesh, "front"), image.Rect(0, 0, 400, 400), 1); len(lines) == 0 {
		t.Fatal("a smaller far box was treated as the overall box")
	}
}

func TestBottomViewProjectsOffsetBody(t *testing.T) {
	bounds := stlBounds{Max: [3]float64{100, 100, 10}}
	body := stlBounds{Min: [3]float64{75, 25, 0}, Max: [3]float64{90, 40, 5}}
	points := testProjectedPoints(t, bounds, body, "bottom", image.Rect(0, 0, 100, 100))
	// Looking up with -Y as the camera up vector, X runs right and Y runs down.
	nearPoint(t, points[0], cadPoint{72, 28})
}

func TestDimensionStrokeClearance(t *testing.T) {
	s := cadStroke{{0, 0}, {10, 10}}
	for _, tc := range []struct {
		line cadStroke
		near bool
	}{
		{cadStroke{{0, 10}, {10, 0}}, true},
		{cadStroke{{10, 10}, {20, 10}}, true},
		{cadStroke{{2, 2}, {6, 6}}, true},
		{cadStroke{{0, 1}, {10, 11}}, true},
		{cadStroke{{0, 4}, {6, 10}}, false},
		{cadStroke{{12, 12}, {13, 13}}, false},
	} {
		if s.near(tc.line, 1) != tc.near || tc.line.near(s, 1) != tc.near {
			t.Fatalf("clearance of %v and %v", s, tc.line)
		}
	}
}

func TestBodyLabelAvoidsSolidPixels(t *testing.T) {
	patch := image.Rect(2, 2, 12, 12)
	pen := cadDimensionPen{image: image.NewRGBA(image.Rect(0, 0, 16, 16))}
	if !pen.clearLabel(patch) {
		t.Fatal("transparent background blocked label")
	}
	for i := range pen.image.Pix {
		pen.image.Pix[i] = 255
	}
	if !pen.clearLabel(patch) {
		t.Fatal("white background blocked label")
	}
	pen.image.Pix[pen.image.PixOffset(6, 6)] = 0
	if pen.clearLabel(patch) {
		t.Fatal("label allowed on top of body")
	}
}

func TestThumbnailKeepsBothOverallDimensions(t *testing.T) {
	const size = 256
	mesh := stlBounds{Max: [3]float64{100, 100, 100}}
	doc := measurements.Document{BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]}, Unit: measurements.UnitMM}
	o := CADOpts{Size: new(size), Background: CADBackgroundTr, View: "front"}
	got, err := cadDimensionImage(image.NewRGBA(image.Rect(0, 0, size, size)), mesh, doc, o, 1, testProjection(mesh, o.View))
	if err != nil {
		t.Fatal(err)
	}
	// On a blank square front view only the two shafts reach these
	// strips. Check a continuous run away from the centered labels.
	horizontal, vertical := 0, 0
	for i := size * 3 / 4; i < size; i++ {
		h, v := 0, 0
		for j := size / 3; j < size*2/3; j++ {
			if _, _, _, a := got.At(j, i).RGBA(); a != 0 {
				h++
			}
			if _, _, _, a := got.At(i, j).RGBA(); a != 0 {
				v++
			}
		}
		horizontal = max(horizontal, h)
		vertical = max(vertical, v)
	}
	if min(horizontal, vertical) < size/4 {
		t.Fatalf("overall shaft coverage horizontal %d vertical %d", horizontal, vertical)
	}
}

func TestTechnicalDimensionPalette(t *testing.T) {
	const size = 1000
	mesh := stlBounds{Max: [3]float64{60, 40, 60}}
	doc := measurements.Document{
		BBox: measurements.BBox{Min: mesh.Min[:], Max: mesh.Max[:]},
		Unit: measurements.UnitMM,
	}
	for _, mode := range []string{"technical", "realistic"} {
		t.Run(mode, func(t *testing.T) {
			opts := CADOpts{Size: new(size), Background: CADBackgroundTr, View: "iso", RenderMode: mode}
			src := image.NewRGBA(image.Rect(0, 0, size, size))
			frame, err := cadDimensionImage(src, mesh, doc, opts, 1, testProjection(mesh, opts.View))
			if err != nil {
				t.Fatal(err)
			}
			blue, dark, title := 0, 0, 0
			for y := range size {
				for x := range size {
					r, g, b, a := frame.At(x, y).RGBA()
					if a < 0x8000 {
						continue
					}
					if b > r+0x3000 && g > r+0x2000 {
						blue++
					}
					if y < size/10 && r == 66*257 && g == 84*257 && b == 96*257 {
						title++
					}
					if y > size/10 && r == 42*257 && g == 46*257 && b == 48*257 {
						dark++
					}
				}
			}
			if mode == "technical" && (blue < 400 || dark < 40 || title < 40) {
				t.Fatalf("missing technical guides (%d), dimensions (%d) or heading (%d)", blue, dark, title)
			}
			if mode == "realistic" && (blue != 0 || dark != 0 || title != 0) {
				t.Fatal("technical palette leaked into realistic preview")
			}
		})
	}
}
