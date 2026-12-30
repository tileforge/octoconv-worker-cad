// Package drawing projects a bounded model mesh to vector drawing sheets.
package drawing

import (
	"context"
	"errors"
	"math"
	"sort"
)

const (
	MaxTriangles = 250000
	MaxSegments  = 150000
	maxTests     = 24_000_000
	gridSide     = 48
)

var (
	ErrComplex = errors.New("drawing exceeds projection budget")
	ErrEmpty   = errors.New("no projectable geometry")
)

type Point [3]float64
type Triangle [3]Point
type Segment [2]Point

func sub(p, q Point) Point { return Point{p[0] - q[0], p[1] - q[1], p[2] - q[2]} }
func cross(a, b Point) Point {
	return Point{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func dot(a, b Point) float64       { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func mul(p Point, k float64) Point { return Point{k * p[0], k * p[1], k * p[2]} }
func mix(p, q Point, t float64) Point {
	return Point{p[0] + t*(q[0]-p[0]), p[1] + t*(q[1]-p[1]), p[2] + t*(q[2]-p[2])}
}

type basis struct{ right, up, eye Point }

var bases = [4]basis{
	{Point{1, 0, 0}, Point{0, 0, 1}, Point{0, -1, 0}},
	{Point{0, 1, 0}, Point{0, 0, 1}, Point{1, 0, 0}},
	{Point{1, 0, 0}, Point{0, 1, 0}, Point{0, 0, 1}},
	{Point{1 / math.Sqrt2, 1 / math.Sqrt2, 0}, mul(Point{-1, 1, 2}, 1/math.Sqrt(6)), mul(Point{1, -1, 1}, 1/math.Sqrt(3))},
}

func (b basis) project(p Point) Point { return Point{dot(p, b.right), -dot(p, b.up), dot(p, b.eye)} }

type meshEdge struct {
	a, b          uint32
	first, second int
	same          bool
}
type mesh struct {
	points  []Point
	faces   [][3]uint32
	normals []Point
	edges   []meshEdge
}

func indexMesh(faces []Triangle, wires []Segment) mesh {
	var m mesh
	vertices := make(map[Point]uint32)
	lookup := make(map[[2]uint32]int)
	vertex := func(p Point) uint32 {
		id, ok := vertices[p]
		if !ok {
			id = uint32(len(m.points))
			m.points = append(m.points, p)
			vertices[p] = id
		}
		return id
	}
	for _, t := range faces {
		n := cross(sub(t[1], t[0]), sub(t[2], t[0]))
		length := math.Sqrt(dot(n, n))
		if length == 0 {
			continue
		}
		id := len(m.faces)
		m.normals = append(m.normals, mul(n, 1/length))
		ids := [3]uint32{vertex(t[0]), vertex(t[1]), vertex(t[2])}
		m.faces = append(m.faces, ids)
		for j, a := range ids {
			b := ids[(j+1)%3]
			key := [2]uint32{min(a, b), max(a, b)}
			if i, ok := lookup[key]; ok {
				edge := &m.edges[i]
				if edge.second == -1 {
					edge.second = id
					edge.same = a == edge.a
				} else {
					edge.second = -2
				}
			} else {
				lookup[key] = len(m.edges)
				m.edges = append(m.edges, meshEdge{a, b, id, -1, false})
			}
		}
	}
	for _, w := range wires {
		m.edges = append(m.edges, meshEdge{vertex(w[0]), vertex(w[1]), -1, -1, false})
	}
	return m
}

// Keep silhouettes and creases without drawing the triangulation of smooth faces.
func (m mesh) feature(e meshEdge, eye Point) bool {
	if e.second < 0 {
		return true
	}
	a, b := m.normals[e.first], m.normals[e.second]
	if e.same {
		b = mul(b, -1)
	}
	if dot(a, b) < math.Cos(math.Pi/9) {
		return true
	}
	x, y := dot(a, eye), dot(b, eye)
	return x*y < -1e-15 || (math.Abs(x) < 1e-10) != (math.Abs(y) < 1e-10)
}

type interval struct{ lo, hi float64 }

// Keep the part of [lo,hi] where linear interpolation from a to b is >= 0.
func (r *interval) clip(a, b float64) bool {
	if a < 0 && b < 0 {
		return false
	}
	if a < 0 {
		r.lo = max(r.lo, a/(a-b))
	} else if b < 0 {
		r.hi = min(r.hi, a/(a-b))
	}
	return r.hi-r.lo > 1e-9
}

// A point is hidden only inside a projected triangle and strictly behind
// its plane. All three side tests and the depth test are affine along a line.
func occlusion(a, b Point, t Triangle) (interval, bool) {
	r := interval{0, 1}
	normal := cross(sub(t[1], t[0]), sub(t[2], t[0]))
	if math.Abs(normal[2]) < 1e-16 {
		return r, false
	}
	sign := math.Copysign(1, normal[2])
	for i, p := range t {
		d := sub(t[(i+1)%3], p)
		side := func(q Point) float64 { return sign*(d[0]*(q[1]-p[1])-d[1]*(q[0]-p[0])) + 1e-15 }
		if !r.clip(side(a), side(b)) {
			return r, false
		}
	}
	depth := func(q Point) float64 { return -sign*dot(normal, sub(q, t[0])) - math.Abs(normal[2])*1e-7 }
	ok := r.clip(depth(a), depth(b))
	return r, ok
}

type view struct {
	lo, hi        Point
	solid, hidden []Segment
}

func (v view) size(i int) float64   { return v.hi[i] - v.lo[i] }
func (v view) center(i int) float64 { return (v.lo[i] + v.hi[i]) * .5 }

func tile(x float64) int { return max(0, min(gridSide-1, int((x+1)*gridSide/2))) }

type grid [gridSide][gridSide][]int

func (g *grid) add(t Triangle, id int) int {
	x0, x1 := tile(min(t[0][0], t[1][0], t[2][0])), tile(max(t[0][0], t[1][0], t[2][0]))
	y0, y1 := tile(min(t[0][1], t[1][1], t[2][1])), tile(max(t[0][1], t[1][1], t[2][1]))
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			g[x][y] = append(g[x][y], id)
		}
	}
	return (x1 - x0 + 1) * (y1 - y0 + 1)
}

// Points are centered and normalized by the longest axis before projection.
func (m mesh) project(ctx context.Context, b basis, showHidden bool) (view, error) {
	var v view
	if len(m.points) == 0 {
		return v, ErrEmpty
	}
	points := make([]Point, len(m.points))
	for i, p := range m.points {
		q := b.project(p)
		points[i] = q
		if i == 0 {
			v.lo, v.hi = q, q
		}
		for j := range 2 {
			v.lo[j] = min(v.lo[j], q[j])
			v.hi[j] = max(v.hi[j], q[j])
		}
	}
	triangle := func(i int) Triangle { f := m.faces[i]; return Triangle{points[f[0]], points[f[1]], points[f[2]]} }
	var index grid
	refs := 0
	for i := range m.faces {
		refs += index.add(triangle(i), i)
		if refs > 3_000_000 {
			return v, ErrComplex
		}
	}
	seen := make([]int, len(m.faces))
	var ranges []interval
	tests := 0
	for i, e := range m.edges {
		if i%256 == 0 && ctx.Err() != nil {
			return v, ctx.Err()
		}
		if !m.feature(e, b.eye) {
			continue
		}
		a, z := points[e.a], points[e.b]
		length := math.Hypot(a[0]-z[0], a[1]-z[1])
		if length < 1e-9 {
			continue
		}
		ranges = ranges[:0]
		for x := tile(min(a[0], z[0])); x <= tile(max(a[0], z[0])); x++ {
			for y := tile(min(a[1], z[1])); y <= tile(max(a[1], z[1])); y++ {
				bucket := index[x][y]
				tests += len(bucket) + 1
				if tests > maxTests {
					return v, ErrComplex
				}
				for _, j := range bucket {
					if seen[j] == i+1 || j == e.first || j == e.second {
						continue
					}
					seen[j] = i + 1
					if r, ok := occlusion(a, z, triangle(j)); ok {
						ranges = append(ranges, r)
					}
				}
			}
		}
		sort.Slice(ranges, func(i, j int) bool { return ranges[i].lo < ranges[j].lo })
		segment := func(low, high float64) Segment { return Segment{mix(a, z, low), mix(a, z, high)} }
		cursor := 0.
		for j := 0; j < len(ranges); {
			r := ranges[j]
			j++
			for j < len(ranges) && ranges[j].lo <= r.hi+1e-8 {
				r.hi = max(r.hi, ranges[j].hi)
				j++
			}
			// Do not turn the plane tolerance at a shared endpoint into a visible dot.
			if (r.lo-cursor)*length > 1e-6 {
				v.solid = append(v.solid, segment(cursor, r.lo))
			}
			if showHidden {
				v.hidden = append(v.hidden, segment(r.lo, r.hi))
			}
			cursor = r.hi
		}
		if (1-cursor)*length > 1e-6 {
			v.solid = append(v.solid, segment(cursor, 1))
		}
		if len(v.solid)+len(v.hidden) > MaxSegments {
			return v, ErrComplex
		}
	}
	return v, nil
}
