package convert

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

type cadPoint [2]float64

func (p cadPoint) add(q cadPoint) cadPoint { return cadPoint{p[0] + q[0], p[1] + q[1]} }
func (p cadPoint) mul(k float64) cadPoint  { return cadPoint{p[0] * k, p[1] * k} }
func (p cadPoint) dot(q cadPoint) float64  { return p[0]*q[0] + p[1]*q[1] }

type cadDimensionLine struct {
	Start, End cadPoint
	Normal     cadPoint
	Value      string
	axis       int
}

const cadMaxBodyDimensions = 12

type cadProjectedBox [8]cadPoint

// Apply the same VTK transform to the mesh and to each body's bounds.
// Subtract the mesh center before scaling to retain small offsets on distant parts.
func (p cadProjection) project(mesh, box stlBounds) (cadProjectedBox, bool) {
	var points cadProjectedBox
	for corner := range points {
		q := cadPoint{p[0][3], p[1][3]}
		for axis := range 3 {
			coord := box.Min[axis]
			if corner&(1<<axis) != 0 {
				coord = box.Max[axis]
			}
			d := coord - (mesh.Min[axis]+mesh.Max[axis])/2
			q[0] += d * p[0][axis]
			q[1] += d * p[1][axis]
		}
		// Check the result too: finite inputs can overflow in the transform.
		if !(q[0] >= 0 && q[0] <= 1 && q[1] >= 0 && q[1] <= 1) {
			return cadProjectedBox{}, false
		}
		points[corner] = q
	}
	return points, true
}

func (points cadProjectedBox) in(frame image.Rectangle) [8]cadPoint {
	for i, q := range points {
		points[i] = cadPoint{
			float64(frame.Min.X) + q[0]*float64(frame.Dx()),
			float64(frame.Min.Y) + q[1]*float64(frame.Dy()),
		}
	}
	return points
}

func cadDimensionLines(points [8]cadPoint, box measurements.BBox) []cadDimensionLine {
	lines := make([]cadDimensionLine, 0, 3)
	for axis := range 3 {
		if axis >= len(box.Min) || axis >= len(box.Max) {
			continue
		}
		v := points[1<<axis].add(points[0].mul(-1))
		length := math.Hypot(v[0], v[1])
		if length < 1 {
			continue // A hidden or subpixel axis still appears in the heading.
		}
		normal := cadPoint{-v[1] / length, v[0] / length}
		if normal[1] < -1e-9 || (math.Abs(normal[1]) < 1e-9 && normal[0] < 0) {
			normal = normal.mul(-1)
		}
		best, score := 0, math.Inf(-1)
		for corner, p := range points {
			if corner&(1<<axis) != 0 {
				continue
			}
			if d := p.dot(normal); d > score {
				best, score = corner, d
			}
		}
		lines = append(lines, cadDimensionLine{
			Start: points[best], End: points[best|(1<<axis)], Normal: normal,
			Value: cadDimensionNumber(box.Max[axis] - box.Min[axis]), axis: axis,
		})
	}
	return lines
}

func cadBodyDimensionLines(mesh stlBounds, doc measurements.Document, projection cadProjection, frame image.Rectangle, factor float64) []cadDimensionLine {
	if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return nil
	}
	ranked := make([]int, 0, len(doc.Bodies))
	for i, body := range doc.Bodies {
		if cadBoxNear(body.BBox, doc.BBox) || !cadBoxFinite(body.BBox) {
			continue
		}
		ranked = append(ranked, i)
	}
	slices.SortStableFunc(ranked, func(a, b int) int {
		da, db := cadBoxDiagonal(doc.Bodies[a].BBox), cadBoxDiagonal(doc.Bodies[b].BBox)
		if da > db {
			return -1
		}
		if da < db {
			return 1
		}
		return a - b
	})
	if len(ranked) > cadMaxBodyDimensions {
		ranked = ranked[:cadMaxBodyDimensions]
	}
	lines := make([]cadDimensionLine, 0, len(ranked)*3)
	for _, i := range ranked {
		body, ok := cadBoxInMesh(doc.Bodies[i].BBox, factor)
		if !ok {
			continue
		}
		points, ok := projection.project(mesh, body)
		if !ok {
			continue
		}
		lines = append(lines, cadDimensionLines(points.in(frame), doc.Bodies[i].BBox)...)
	}
	return lines
}

func cadBoxInMesh(box measurements.BBox, scale float64) (stlBounds, bool) {
	if len(box.Min) != 3 || len(box.Max) != 3 {
		return stlBounds{}, false
	}
	var b stlBounds
	for axis := range 3 {
		b.Min[axis] = box.Min[axis] * scale
		b.Max[axis] = box.Max[axis] * scale
	}
	return b, true
}

func cadBoxFinite(box measurements.BBox) bool {
	if len(box.Min) != 3 || len(box.Max) != 3 {
		return false
	}
	for axis := range 3 {
		if math.IsNaN(box.Min[axis]) || math.IsInf(box.Min[axis], 0) || math.IsNaN(box.Max[axis]) || math.IsInf(box.Max[axis], 0) {
			return false
		}
	}
	return true
}

func cadBoxNear(a, b measurements.BBox) bool {
	if len(a.Min) != 3 || len(a.Max) != 3 || len(b.Min) != 3 || len(b.Max) != 3 {
		return false
	}
	for axis := range 3 {
		span := math.Max(math.Abs(a.Max[axis]-a.Min[axis]), math.Abs(b.Max[axis]-b.Min[axis]))
		if !cadNearBoxCoord(a.Min[axis], b.Min[axis], span) || !cadNearBoxCoord(a.Max[axis], b.Max[axis], span) {
			return false
		}
	}
	return true
}

func cadNearBoxCoord(a, b, span float64) bool {
	return math.Abs(a-b) <= 1e-6*math.Max(span, 1e-9)
}

func cadBoxDiagonal(box measurements.BBox) float64 {
	var sum float64
	for axis := range 3 {
		d := box.Max[axis] - box.Min[axis]
		sum += d * d
	}
	return math.Sqrt(sum)
}

func cadDimensionNumber(v float64) string {
	if v != 0 && (math.Abs(v) < 0.01 || math.Abs(v) >= 1e6) {
		return strconv.FormatFloat(v, 'g', 4, 64)
	}
	text := strconv.FormatFloat(v, 'f', 2, 64)
	if strings.HasSuffix(text, "0") {
		text = strings.TrimSuffix(text, "0")
	}
	return text
}

func cadDimensionTitle(doc measurements.Document) (string, string) {
	values := make([]string, 3)
	for i := range values {
		values[i] = cadDimensionNumber(doc.BBox.Max[i] - doc.BBox.Min[i])
	}
	unit := doc.Unit
	if unit == measurements.UnitUnspecified {
		unit = "(units unspecified)"
	}
	if doc.UnitSource == measurements.SourceClientAssumed {
		unit += " (assumed)"
	}
	return "Size: " + strings.Join(values, " × "), unit
}

const cadDimensionOffset = 0.04

// The heading may wrap at small sizes. Lay it out once, before the
// technical camera chooses its scale, and reuse the exact glyphs below.
type cadDimensionLayout struct {
	parsed            *opentype.Font
	rows              []cadHeadingRow
	size, titleBottom int
	textSize          float64
	technical         bool
}

type cadHeadingRow struct {
	label *image.RGBA
	rect  image.Rectangle
}

func (l *cadDimensionLayout) space(view string) (left, top, end float64) {
	side := float64(l.size)
	margin := side * 0.04
	gutter := side*cadDimensionOffset + l.textSize*1.4
	left = margin
	if view == CADViewIso {
		left += gutter / 2
	}
	return left, float64(l.titleBottom) + side*0.02, side - margin - gutter
}

// Auto resolves inside VTK, so send the available spans for both camera types.
func (l *cadDimensionLayout) fit() [3]float64 {
	iso, top, end := l.space(CADViewIso)
	axial, _, _ := l.space("front")
	return [3]float64{end - iso, end - axial, end - top}
}

// A fitted camera leaves blank bands for annotations. Recover the original
// square viewport from the VTK projection and the verified mesh extents.
// Only discount bands that match the layout to within a pixel.
func (l *cadDimensionLayout) viewport(camera cadCamera, bounds stlBounds, size int) int {
	if l == nil || !l.technical {
		return size
	}
	var spans [2]float64
	for i, row := range camera.projection {
		for j, extent := range bounds.Extents() {
			spans[i] += math.Abs(row[j]) * extent * float64(size)
		}
	}
	left, top, end := l.space(camera.view)
	slack := min(end-left-spans[0], end-top-spans[1])
	if !(slack >= -1e-6 && slack < 1) {
		return size
	}
	// cad-render leaves a 6% camera border on each side.
	return min(size, int(math.Round(max(spans[0], spans[1])/0.88)))
}

func (l *cadDimensionLayout) frame(points cadProjectedBox, view string) image.Rectangle {
	size := l.size
	side := float64(size)
	left, top, end := l.space(view)
	var width, height float64
	for _, p := range points.in(image.Rect(0, 0, size, size)) {
		width = max(width, math.Abs(2*p[0]-side))
		height = max(height, math.Abs(2*p[1]-side))
	}
	scale := min(1.0, (end-left)/width, (end-top)/height)
	n := int(math.Floor(side * scale))
	// Do not resample a fitted camera for a floating-point rounding error.
	if l.technical && scale >= 1-1e-9 {
		n = size
	}
	x := int(math.Round((left + end - float64(n)) / 2))
	y := int(math.Round((top + end - float64(n)) / 2))
	return image.Rect(x, y, x+n, y+n)
}

func (l *cadDimensionLayout) annotate(
	src image.Image,
	bounds stlBounds,
	doc measurements.Document,
	opts CADOpts,
	factor float64,
	projection cadProjection,
) (image.Image, error) {
	size := *opts.Size
	points, ok := projection.project(bounds, bounds)
	if !ok {
		return nil, fmt.Errorf("%w: the projected mesh is outside the frame", ErrCADRenderRejected)
	}
	lo, hi := points[0], points[0]
	for _, p := range points[1:] {
		for i := range p {
			lo[i], hi[i] = min(lo[i], p[i]), max(hi[i], p[i])
		}
	}
	if max(hi[0]-lo[0], hi[1]-lo[1])*float64(size) < 1 {
		return nil, fmt.Errorf("%w: the projected mesh is smaller than one pixel", ErrCADRenderRejected)
	}
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	if opts.Background == CADBackgroundOpq {
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	}
	face, err := opentype.NewFace(l.parsed, &opentype.FaceOptions{Size: l.textSize, DPI: 72})
	if err != nil {
		return nil, fmt.Errorf("create dimension font: %w", err)
	}
	defer face.Close()
	textSize := l.textSize
	technical := l.technical
	ink := image.NewUniform(color.RGBA{R: 43, G: 57, B: 69, A: 255})
	pen := cadDimensionPen{image: dst, ink: ink, width: max(1.15, float64(size)/600)}
	for _, row := range l.rows {
		draw.BiLinear.Scale(dst, row.rect, row.label, row.label.Bounds(), draw.Over, nil)
	}
	pen.safe = dst.Bounds().Inset(size / 50)
	pen.safe.Min.Y = l.titleBottom
	if technical {
		pen.ink = image.NewUniform(color.RGBA{R: 42, G: 46, B: 48, A: 255})
		pen.width = max(1.15, float64(size)/690)
	}
	frame := l.frame(points, opts.View)
	// The empty camera border can extend into the heading.
	model := dst.SubImage(image.Rect(0, l.titleBottom, size, size)).(*image.RGBA)
	if technical && frame.Size() == src.Bounds().Size() {
		draw.Draw(model, frame, src, src.Bounds().Min, draw.Over)
	} else {
		draw.ApproxBiLinear.Scale(model, frame, src, src.Bounds(), draw.Over, nil)
	}
	// Prioritise the overall box. Secondary annotations share a small
	// screen-space budget and must not repeat a visible span on the same axis.
	var shown [3][]string
	var guides []cadStroke
	for _, line := range cadDimensionLines(points.in(frame), doc.BBox) {
		if pen.dimension(line, face, textSize, false) {
			if technical {
				guides = append(guides, cadStroke{line.Start, line.End})
			}
			shown[line.axis] = append(shown[line.axis], line.Value)
		}
	}
	budget := min(4, max(1, size/360))
	for _, line := range cadBodyDimensionLines(bounds, doc, projection, frame, factor) {
		if len(doc.Bodies) > 3 && math.Hypot(line.End[0]-line.Start[0], line.End[1]-line.Start[1]) < 4*textSize {
			continue
		}
		if slices.Contains(shown[line.axis], line.Value) {
			continue
		}
		if pen.dimension(line, face, textSize, true) {
			shown[line.axis] = append(shown[line.axis], line.Value)
			budget--
			if budget == 0 {
				break
			}
		}
	}
	pen.drawGuides(guides)
	return dst, nil
}

type cadDimensionPen struct {
	image   *image.RGBA
	ink     *image.Uniform
	width   float64
	labels  []image.Rectangle
	strokes []cadStroke
	safe    image.Rectangle
}

func newCADDimensionLayout(doc measurements.Document, opts CADOpts) (*cadDimensionLayout, error) {
	size := *opts.Size
	parsed, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return nil, fmt.Errorf("parse dimension font: %w", err)
	}
	titleSize := max(12.5, float64(size)*0.034)
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: titleSize, DPI: 72})
	if err != nil {
		return nil, fmt.Errorf("create heading font: %w", err)
	}
	defer face.Close()
	l := &cadDimensionLayout{parsed: parsed, size: size, textSize: max(11.0, float64(size)*0.025),
		technical: opts.Resolved().RenderMode == "technical"}
	ink := image.NewUniform(color.RGBA{R: 43, G: 57, B: 69, A: 255})
	if l.technical {
		ink = image.NewUniform(color.RGBA{R: 66, G: 84, B: 96, A: 255})
	}
	y := size * 4 / 100
	width := size * 90 / 100
	title, unit := cadDimensionTitle(doc)
	rows := []string{title + " " + unit}
	if font.MeasureString(face, rows[0]).Ceil()+2 > width {
		// Keep unit provenance legible on thumbnails.
		rows = []string{title, unit}
	}
	for _, row := range rows {
		label := cadDimensionText(row, face, ink)
		w, h := label.Bounds().Dx(), label.Bounds().Dy()
		if w > width {
			w, h = width, h*width/w
		}
		x := (size - w) / 2
		l.rows = append(l.rows, cadHeadingRow{label, image.Rect(x, y, x+w, y+h)})
		y += h + 3
	}
	l.titleBottom = y
	return l, nil
}

func (p cadDimensionPen) polygon(points ...cadPoint) {
	lo, hi := points[0], points[0]
	for _, point := range points[1:] {
		for axis := range 2 {
			lo[axis], hi[axis] = min(lo[axis], point[axis]), max(hi[axis], point[axis])
		}
	}
	rect := image.Rect(int(math.Floor(lo[0]))-1, int(math.Floor(lo[1]))-1,
		int(math.Ceil(hi[0]))+1, int(math.Ceil(hi[1]))+1).Intersect(p.image.Bounds())
	if rect.Empty() {
		return
	}
	r := vector.NewRasterizer(rect.Dx(), rect.Dy())
	local := func(point cadPoint) (float32, float32) {
		return float32(point[0] - float64(rect.Min.X)), float32(point[1] - float64(rect.Min.Y))
	}
	r.MoveTo(local(points[0]))
	for _, point := range points[1:] {
		r.LineTo(local(point))
	}
	r.ClosePath()
	r.Draw(p.image, rect, p.ink, image.Point{})
}

func (p cadDimensionPen) line(a, b cadPoint) {
	v := b.add(a.mul(-1))
	length := math.Hypot(v[0], v[1])
	if length == 0 {
		return
	}
	n := cadPoint{-v[1], v[0]}.mul(p.width / (2 * length))
	p.polygon(a.add(n), b.add(n), b.add(n.mul(-1)), a.add(n.mul(-1)))
}

// Guides are optional. Draw them last so they cannot displace a dimension
// or overprint labels and extension lines of individual bodies.
func (p *cadDimensionPen) drawGuides(guides []cadStroke) {
	if len(guides) == 0 {
		return
	}
	size := float64(p.image.Bounds().Dx())
	radius := max(1.7, size*0.0038)
	padding := int(math.Ceil(radius))
	guide := *p
	guide.ink = image.NewUniform(color.RGBA{R: 95, G: 187, B: 228, A: 255})
	guide.width = max(1.1, size/835)
	var corners []cadPoint
	inside := p.safe.Inset(padding)
	for _, s := range guides {
		if !image.Pt(int(s[0][0]), int(s[0][1])).In(inside) ||
			!image.Pt(int(s[1][0]), int(s[1][1])).In(inside) ||
			slices.ContainsFunc(p.labels, func(r image.Rectangle) bool { return s.overlaps(r.Inset(-padding)) }) ||
			slices.ContainsFunc(p.strokes, func(line cadStroke) bool { return s.near(line, 0) }) {
			continue
		}
		guide.line(s[0], s[1])
		for _, pt := range s {
			if !slices.Contains(corners, pt) {
				corners = append(corners, pt)
			}
		}
	}
	guide.ink = image.NewUniform(color.RGBA{R: 125, G: 141, B: 150, A: 255})
	for _, pt := range corners {
		guide.dot(pt, radius)
	}
	guide.ink = image.White
	for _, pt := range corners {
		guide.dot(pt, radius*0.7)
	}
}

func (p cadDimensionPen) dot(center cadPoint, radius float64) {
	var points [20]cadPoint
	for i := range points {
		sine, cosine := math.Sincos(2 * math.Pi * float64(i) / float64(len(points)))
		points[i] = center.add(cadPoint{cosine, sine}.mul(radius))
	}
	p.polygon(points[:]...)
}

type cadStroke [2]cadPoint

// Separate the stroke and label on the two screen axes, then on the stroke
// normal. A diagonal's bounding rectangle alone covers much of the model.
func (s cadStroke) overlaps(r image.Rectangle) bool {
	a, b := s[0], s[1]
	if max(a[0], b[0]) < float64(r.Min.X) || min(a[0], b[0]) > float64(r.Max.X) ||
		max(a[1], b[1]) < float64(r.Min.Y) || min(a[1], b[1]) > float64(r.Max.Y) {
		return false
	}
	n := cadPoint{a[1] - b[1], b[0] - a[0]}
	center := cadPoint{float64(r.Min.X+r.Max.X) / 2, float64(r.Min.Y+r.Max.Y) / 2}
	extent := (math.Abs(n[0])*float64(r.Dx()) + math.Abs(n[1])*float64(r.Dy())) / 2
	return math.Abs(n.dot(a)-n.dot(center)) <= extent
}

// Test both screen axes and both stroke normals. This also catches
// parallel shafts that would print as one thick line after downsampling.
func (s cadStroke) near(t cadStroke, gap float64) bool {
	for _, axis := range []cadPoint{{1, 0}, {0, 1}, {s[0][1] - s[1][1], s[1][0] - s[0][0]}, {t[0][1] - t[1][1], t[1][0] - t[0][0]}} {
		a, b := s[0].dot(axis), s[1].dot(axis)
		c, d := t[0].dot(axis), t[1].dot(axis)
		pad := gap * math.Hypot(axis[0], axis[1])
		if max(a, b)+pad < min(c, d) || max(c, d)+pad < min(a, b) {
			return false
		}
	}
	return true
}

// Body labels must fit on the page background, including when the
// actual model silhouette extends well past a smaller body's bounds.
func (p cadDimensionPen) clearLabel(rect image.Rectangle) bool {
	for y := rect.Min.Y; y < rect.Max.Y; y += 2 {
		for x := rect.Min.X; x < rect.Max.X; x += 2 {
			c := p.image.RGBAAt(x, y)
			if c.A > 24 && (c.A < 245 || min(c.R, c.G, c.B) < 245) {
				return false
			}
		}
	}
	return true
}

func (p *cadDimensionPen) dimension(line cadDimensionLine, face font.Face, textSize float64, secondary bool) bool {
	size := float64(p.image.Bounds().Dx())
	offset := line.Normal.mul(size * cadDimensionOffset)
	a, b := line.Start.add(offset), line.End.add(offset)
	v := b.add(a.mul(-1))
	length := math.Hypot(v[0], v[1])
	tangent := v.mul(1 / length)
	arrow := max(3.5, size*0.01)
	label := cadDimensionText(line.Value, face, p.ink)
	labelWidth := float64(label.Bounds().Dx())
	space := length - labelWidth
	extensionGap := size * 0.007
	strokes := [3]cadStroke{{a, b}}
	for i, end := range []cadPoint{line.Start, line.End} {
		strokes[i+1] = cadStroke{end.add(line.Normal.mul(extensionGap)), end.add(line.Normal.mul(size * (cadDimensionOffset + 0.011)))}
	}
	sign := 1.0
	if space < 4*arrow {
		sign = -1
		strokes[0] = cadStroke{a.add(tangent.mul(-2 * arrow)), b.add(tangent.mul(2 * arrow))}
		space += 4 * arrow
	}
	// Reserve the whole annotation before painting. Neither extension lines
	// nor arrowheads of a later body may cross a higher priority label.
	padding := int(math.Ceil(arrow * 0.3))
	clearance := float64(padding)
	if !secondary {
		// At thumbnail sizes rounded arrow padding can span the gap
		// between non-intersecting extensions at a shared corner.
		clearance = min(clearance, extensionGap/2)
	}
	for _, s := range strokes {
		for _, end := range s {
			if !image.Pt(int(end[0]), int(end[1])).In(p.safe) {
				return false
			}
		}
		for _, prior := range p.strokes {
			if s.near(prior, clearance) {
				return false
			}
		}
		for _, occupied := range p.labels {
			if s.overlaps(occupied.Inset(-padding)) {
				return false
			}
		}
	}
	center := a.add(b).mul(0.5)
	var shifts []float64
	if space < 0 {
		// Even the extended line is too short. Try the value just beyond
		// either arrow tail, aligned with the shaft.
		outside := length/2 + 2*arrow + 2*p.width + labelWidth/2
		shifts = []float64{outside, -outside}
	} else {
		center = center.add(line.Normal.mul(textSize * 0.85))
		shifts = []float64{0, space / 4, -space / 4, space / 2, -space / 2}
	}
	if !p.text(label, center, tangent, shifts, secondary) {
		return false
	}
	for _, s := range strokes {
		p.line(s[0], s[1])
	}
	p.strokes = append(p.strokes, strokes[:]...)
	for i, end := range []cadPoint{a, b} {
		direction := tangent.mul(sign)
		if i == 1 {
			direction = direction.mul(-1)
		}
		base := end.add(direction.mul(arrow))
		n := line.Normal.mul(arrow * 0.3)
		p.polygon(end, base.add(n), base.add(n.mul(-1)))
	}
	return true
}

func cadDimensionText(text string, face font.Face, ink image.Image) *image.RGBA {
	bounds, _ := font.BoundString(face, text)
	rect := image.Rect(bounds.Min.X.Floor()-1, bounds.Min.Y.Floor()-1, bounds.Max.X.Ceil()+1, bounds.Max.Y.Ceil()+1)
	img := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	d := font.Drawer{Dst: img, Src: ink, Face: face, Dot: fixed.P(-rect.Min.X, -rect.Min.Y)}
	d.DrawString(text)
	return img
}

func (p *cadDimensionPen) text(label *image.RGBA, center, tangent cadPoint, shifts []float64, secondary bool) bool {
	w, h := float64(label.Bounds().Dx()), float64(label.Bounds().Dy())
	c, s := tangent[0], tangent[1]
	if c < 0 {
		c, s = -c, -s
	}
	halfW, halfH := (math.Abs(c)*w+math.Abs(s)*h)/2, (math.Abs(s)*w+math.Abs(c)*h)/2
	// Slide only along the dimension line so each value stays with its arrows.
	for _, shift := range shifts {
		candidate := center.add(tangent.mul(shift))
		rect := image.Rect(int(math.Floor(candidate[0]-halfW)), int(math.Floor(candidate[1]-halfH)),
			int(math.Ceil(candidate[0]+halfW)), int(math.Ceil(candidate[1]+halfH)))
		padded := rect.Inset(-2)
		if !rect.In(p.safe) || slices.ContainsFunc(p.labels, padded.Overlaps) ||
			slices.ContainsFunc(p.strokes, func(line cadStroke) bool { return line.overlaps(padded) }) {
			continue
		}
		if secondary && !p.clearLabel(rect) {
			continue
		}
		p.labels = append(p.labels, rect)
		transform := f64.Aff3{c, -s, candidate[0] - c*w/2 + s*h/2, s, c, candidate[1] - s*w/2 - c*h/2}
		draw.BiLinear.Transform(p.image, transform, label, label.Bounds(), draw.Over, nil)
		return true
	}
	return false
}
