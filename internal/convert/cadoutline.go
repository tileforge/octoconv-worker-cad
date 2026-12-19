package convert

import (
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"math"
)

// A wire drawing has no filled surface. For a sparse frame, compare its
// unannotated pixels to the actual projected segments in both directions.
// Require one ordered, closed contour with a substantial projected interior.
func (f CADPixelFacts) matchesOutline(img image.Image, background string, viewport int, mesh io.ReaderAt, segments int, box stlBounds, p cadProjection) bool {
	if img == nil || segments < 3 || segments > 8192 {
		return false
	}
	size := img.Bounds().Dx()
	// cadJudgeViewport already measured coverage and margins in the model
	// viewport. Pixel coordinates and stroke matching still use the full PNG.
	if viewport <= 0 || viewport > size || f.Frac >= cadBlobFracMin ||
		f.Margin < int(cadMarginMin*float64(viewport)) ||
		float64(max(f.BoxW, f.BoxH)) < cadExtentMin*float64(viewport) || cadJudgeAlpha(&f, background) != nil {
		return false
	}

	raw := make([][2][3]float32, segments)
	if binary.Read(io.NewSectionReader(mesh, 0, int64(segments)*24), binary.LittleEndian, raw) != nil {
		return false
	}
	project := func(v [3]float32) cadPoint {
		q := cadPoint{p[0][3], p[1][3]}
		for axis, x := range v {
			d := float64(x) - (box.Min[axis]+box.Max[axis])/2
			q[0] += d * p[0][axis]
			q[1] += d * p[1][axis]
		}
		return cadPoint{q[0] * float64(size), q[1] * float64(size)}
	}

	// Account for the VTK stroke radius and antialiasing. Count every
	// foreground pixel at most once, even where adjacent segments overlap.
	radius := 2 + size/800
	visited := make([]bool, size*size)
	covered := 0
	matches := func(x, y int) bool {
		visible := false
		for j := max(0, y-radius); j <= min(size-1, y+radius); j++ {
			for i := max(0, x-radius); i <= min(size-1, x+radius); i++ {
				c := color.NRGBAModel.Convert(img.At(i, j)).(color.NRGBA)
				r, g, b := cadOnWhite(c.R, c.A), cadOnWhite(c.G, c.A), cadOnWhite(c.B, c.A)
				if min(r, g, b) >= cadBackgroundCutoff {
					continue
				}
				if !visited[j*size+i] {
					covered++
					visited[j*size+i] = true
				}
				luma, _, _ := color.RGBToYCbCr(r, g, b)
				if i >= x-1 && i <= x+1 && j >= y-1 && j <= y+1 && 255-luma >= cadSurfaceMinContrast {
					visible = true
				}
			}
		}
		return visible
	}
	twiceArea := 0.
	budget := 16 * size
	previous := raw[len(raw)-1][1]
	scale := box.Extents()
	tolerance := max(scale[0], scale[1], scale[2]) * 1e-6
	for _, line := range raw {
		for axis, x := range line[0] {
			if math.Abs(float64(x)-float64(previous[axis])) > tolerance {
				return false
			}
		}
		previous = line[1]
		a, b := project(line[0]), project(line[1])
		for _, pt := range [2]cadPoint{a, b} {
			if !(pt[0] >= 0 && pt[1] >= 0 && pt[0] < float64(size) && pt[1] < float64(size)) {
				return false
			}
		}
		twiceArea += a[0]*b[1] - b[0]*a[1]
		dx, dy := b[0]-a[0], b[1]-a[1]
		steps := max(1, int(math.Ceil(math.Hypot(dx, dy))))
		budget -= steps
		if budget < 0 {
			return false
		}
		for k := 0; k <= steps; k++ {
			t := float64(k) / float64(steps)
			if !matches(int(a[0]+t*dx), int(a[1]+t*dy)) {
				return false
			}
		}
	}
	return math.Abs(twiceArea) >= 2*cadBlobFracMin*float64(viewport*viewport) && covered == f.Count
}
