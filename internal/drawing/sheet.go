package drawing

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// Geometry uses model axes in millimetres. Dimensions use the measured
// bounds; placement uses projected extents to keep all line work on paper.
type Model struct {
	Format, Unit, UnitSource string
	Dimensions               Point
	Faces                    []Triangle
	Wires                    []Segment
}
type Options struct {
	Sheet, Projection string
	Hidden            bool
}

type viewInfo struct {
	Name    string     `json:"name"`
	Center  [2]float64 `json:"center_mm"`
	Visible int        `json:"visible_segments"`
	Hidden  int        `json:"hidden_segments"`
}
type report struct {
	Schema     int        `json:"schema_version"`
	Format     string     `json:"format"`
	Sheet      string     `json:"sheet"`
	Paper      [2]float64 `json:"paper_mm"`
	Projection string     `json:"projection"`
	Scale      string     `json:"scale"`
	Unit       string     `json:"source_unit"`
	Source     string     `json:"unit_source"`
	Dimensions Point      `json:"dimensions_mm"`
	Hidden     bool       `json:"hidden_lines"`
	Views      []viewInfo `json:"views"`
}

func normalize(m Model) (mesh, float64, error) {
	if len(m.Faces) > MaxTriangles || len(m.Wires) > MaxSegments {
		return mesh{}, 0, ErrComplex
	}
	var lo, hi Point
	first := true
	visit := func(p Point) {
		if first {
			lo, hi = p, p
			first = false
		}
		for j, x := range p {
			lo[j] = min(lo[j], x)
			hi[j] = max(hi[j], x)
		}
	}
	for _, t := range m.Faces {
		for _, p := range t {
			visit(p)
		}
	}
	for _, w := range m.Wires {
		visit(w[0])
		visit(w[1])
	}
	extent := sub(hi, lo)
	span := max(extent[0], extent[1], extent[2])
	if !(span >= 1e-6 && span <= 1e10) {
		return mesh{}, 0, ErrEmpty
	}
	center := mix(lo, hi, .5)
	local := func(p Point) Point { return mul(sub(p, center), 1/span) }
	for i, t := range m.Faces {
		m.Faces[i] = Triangle{local(t[0]), local(t[1]), local(t[2])}
	}
	for i, w := range m.Wires {
		m.Wires[i] = Segment{local(w[0]), local(w[1])}
	}
	return indexMesh(m.Faces, m.Wires), span, nil
}

func fitScale(limit float64) (float64, string) {
	// Prefer integer ratios, with intermediate reductions for large models.
	ratio := 1.
	label := "1:1"
	for decade := 1.; decade <= 1e10; decade *= 10 {
		for _, factor := range []float64{1, 1.25, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10} {
			v := factor * decade
			name := strconv.FormatFloat(v, 'f', -1, 64)
			if limit < 1 && 1/v <= limit {
				return 1 / v, "1:" + name
			}
			if limit >= 1 && v <= limit {
				ratio, label = v, name+":1"
			}
		}
	}
	return ratio, label
}

func (d *document) title(r report) {
	left, top, right, bottom := 8., 8., d.w-8, d.h-8
	y := bottom - 19
	d.line(frame, left, top, right, top)
	d.line(frame, left, y, right, y)
	d.line(frame, left, top, left, bottom)
	d.line(frame, right, top, right, bottom)
	d.line(frame, left, bottom, right, bottom)
	for _, x := range []float64{right - 169, right - 105, right - 64, right - 32} {
		d.line(gridLine, x, y, x, bottom)
	}
	block := func(x float64, small, large string) {
		d.text(x+4, y+6, 2.4, small, dimension.color, true, false)
		size := 4.1
		if len(large) > 20 {
			size = min(size, 86/float64(len(large)))
		}
		d.text(x+4, y+14, size, large, outline.color, true, false)
	}
	block(left, "OCTOCONV    /    "+strings.ToUpper(r.Format), "MODEL VIEWS")
	note := "EXTENTS    /    mm"
	if r.Source != "declared" {
		note = "EXTENTS    /    mm   *"
	}
	dims := r.Dimensions
	block(right-169, note, labelMM(dims[0])+" x "+labelMM(dims[1])+" x "+labelMM(dims[2]))
	angle := "FIRST ANGLE"
	if r.Projection == "third_angle" {
		angle = "THIRD ANGLE"
	}
	block(right-105, "PROJECTION", angle)
	block(right-64, "SCALE", r.Scale)
	block(right-32, "SHEET", strings.ToUpper(r.Sheet)+"   1/1")
	foot := "REFERENCE ONLY    /    MESH PROJECTION"
	if r.Source == "none" {
		foot += "     * SOURCE UNIT UNKNOWN    /    OUTPUT MM"
	} else if r.Source == "declared" && r.Unit != "mm" {
		foot += "     SOURCE UNIT    /    " + strings.ToUpper(r.Unit)
	} else if r.Source != "declared" {
		foot += "     * SOURCE UNIT ASSUMED    /    " + strings.ToUpper(r.Unit)
	}
	d.text(left, bottom+4.5, 2.3, foot, frame.color, false, false)
	d.text(right-51, bottom+4.5, 2.3, "PRINT AT 100%    /    DO NOT FIT", frame.color, false, false)
}

func (d *document) paint(v view, x, y, scale float64) {
	transform := func(lines []Segment) {
		for i, s := range lines {
			for k, p := range s {
				lines[i][k] = Point{x + (p[0]-v.center(0))*scale, y + (p[1]-v.center(1))*scale, 0}
			}
		}
	}
	transform(v.hidden)
	transform(v.solid)
	d.path(invisible, v.hidden)
	d.path(outline, v.solid)
}

// Sheet consumes the supplied mesh. It uses one scale for all four views,
// with projected X and Z coordinates aligned across the orthographic views.
func Sheet(ctx context.Context, m Model, o Options, target string) ([]byte, []byte, error) {
	if target != "pdf" && target != "svg" {
		return nil, nil, ErrEmpty
	}
	for _, v := range m.Dimensions {
		if !(v >= 0 && v <= 1e10) {
			return nil, nil, ErrEmpty
		}
	}
	indexed, span, err := normalize(m)
	if err != nil {
		return nil, nil, err
	}
	var views [4]view
	count := 0
	for i, b := range bases {
		v, err := indexed.project(ctx, b, o.Hidden && i != 3)
		if err != nil {
			return nil, nil, err
		}
		views[i] = v
		count += len(v.solid) + len(v.hidden)
		if count > MaxSegments {
			return nil, nil, ErrComplex
		}
	}
	if count == 0 {
		return nil, nil, ErrEmpty
	}
	d := document{w: 420, h: 297, svg: target == "svg"}
	if o.Sheet == "a4" {
		d.w, d.h = 297, 210
	}
	left, top, right, bottom := 8., 8., d.w-8, d.h-27
	xWidth := views[0].size(0)
	sideWidth := max(views[1].size(0), views[3].size(0))
	height := views[0].size(1)
	bottomHeight := max(views[2].size(1), views[3].size(1))
	ratio, label := fitScale(min((right-left-66)/((xWidth+sideWidth)*span), (bottom-top-61)/((height+bottomHeight)*span)))
	scale := ratio * span
	r := report{1, m.Format, o.Sheet, [2]float64{d.w, d.h}, o.Projection, label, m.Unit, m.UnitSource, m.Dimensions, o.Hidden, nil}
	d.title(r)
	// Split spare space evenly so even narrow views have room for labels.
	widthF := (right - left + (xWidth-sideWidth)*scale) / 2
	heightF := (bottom - top + (height-bottomHeight)*scale) / 2
	splitX, splitY := right-widthF, top+heightF
	third := o.Projection == "third_angle"
	if third {
		splitX, splitY = left+widthF, bottom-heightF
	}
	d.line(gridLine, splitX, top, splitX, bottom)
	d.line(gridLine, left, splitY, right, splitY)
	for i, v := range views {
		lx, rx, ty, by := left, splitX, top, splitY
		if (i%2 == 0) != third {
			lx, rx = splitX, right
		}
		if (i >= 2) != third {
			ty, by = splitY, bottom
		}
		x, y := (lx+rx)/2, (ty+by)/2
		if i%2 == 0 {
			x -= 4
		}
		if i >= 2 {
			y += 3
		}
		name := [4]string{"front", "right", "top", "isometric"}[i]
		r.Views = append(r.Views, viewInfo{name, [2]float64{x, y}, len(v.solid), len(v.hidden)})
		d.text(lx+4, ty+6.1, 2.8, "0"+strconv.Itoa(i+1)+"   /   "+strings.ToUpper(name), frame.color, true, false)
		d.paint(v, x, y, scale)
		w, h := v.size(0)*scale, v.size(1)*scale
		if i <= 1 {
			d.measure(x-w/2, y+h/2, w, m.Dimensions[i], false)
		}
		if i == 0 {
			d.measure(x+w/2, y+h/2, h, m.Dimensions[2], true)
		}
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	meta, err := json.Marshal(r)
	if err != nil {
		return nil, nil, err
	}
	out, err := d.finish()
	return out, meta, err
}
