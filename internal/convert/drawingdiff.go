package convert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

// A two-up Gray PNG fits the preview port's 8 MiB even with noisy scans.
const drawingSide = 1920
const MaxDrawingPairBytes = 50 << 20

type DrawingOptions struct {
	Align              bool
	Page, RevisionPage int
}

type drawingReport struct {
	Format       string    `json:"format"`
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	Page         int       `json:"page,omitempty"`
	RevisionPage int       `json:"revision_page,omitempty"`
	DPI          float64   `json:"dpi,omitempty"`
	Unit         string    `json:"unit,omitempty"`
	Frame        []float64 `json:"frame,omitempty"`
	Align        bool      `json:"align"`
	DX           int       `json:"dx"`
	DY           int       `json:"dy"`
	Added        int       `json:"added_pixels"`
	Removed      int       `json:"removed_pixels"`
	Common       int       `json:"common_pixels"`
	Changed      bool      `json:"changed"`
}

// CompareDrawings isolates the two parsers from one another. Only decoded
// pixels and validated extents cross the per-revision sandbox boundary.
func (c CADConverter) CompareDrawings(ctx context.Context, format string, data [2][]byte, opts DrawingOptions) ([][]byte, error) {
	if format != "pdf" && format != "dxf" {
		return nil, ErrCADUnreadable
	}
	if len(data[0])+len(data[1]) > MaxDrawingPairBytes {
		return nil, ErrCADInputTooLarge
	}
	root, err := os.MkdirTemp("", "octoconv-draw-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	var dirs [2]string
	for i, b := range data {
		dir := filepath.Join(root, strconv.Itoa(i))
		dirs[i] = dir
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "input."+format), b, 0600); err != nil {
			return nil, err
		}
	}
	r := drawingReport{Format: format, Align: opts.Align}
	if format == "pdf" {
		r.Page = max(1, opts.Page)
		r.RevisionPage = opts.RevisionPage
		if r.RevisionPage == 0 {
			r.RevisionPage = r.Page
		}
		err = c.pdfSheets(ctx, dirs, &r)
	} else {
		err = c.dxfSheets(ctx, dirs, &r)
	}
	if err != nil {
		return nil, err
	}
	var sheets [2]*image.Gray
	for i, dir := range dirs {
		sheets[i], err = readSheet(filepath.Join(dir, "sheet.png"))
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return compareSheets(sheets[0], sheets[1], r)
}

var pdfPageLine = regexp.MustCompile(`(?m)^Page +([0-9]+) size: +([0-9.]+) x ([0-9.]+) pts`)

func pdfPageLength(info []byte, page int) (float64, error) {
	// Take Poppler's page record, ignoring metadata preceding it.
	matches := pdfPageLine.FindAllSubmatch(info, -1)
	if len(matches) == 0 || !bytes.Contains(info, []byte("Encrypted:       no")) {
		return 0, ErrCADUnreadable
	}
	fields := matches[len(matches)-1]
	n, _ := strconv.Atoi(string(fields[1]))
	w, ew := strconv.ParseFloat(string(fields[2]), 64)
	h, eh := strconv.ParseFloat(string(fields[3]), 64)
	if n != page || ew != nil || eh != nil || min(w, h) < 1 || max(w, h) > 144000 {
		return 0, ErrCADUnreadable
	}
	return max(w, h), nil
}

func (c CADConverter) pdfSheets(ctx context.Context, dirs [2]string, r *drawingReport) error {
	var longest float64
	pages := [2]int{r.Page, r.RevisionPage}
	var stages [2]engineExec
	for i, dir := range dirs {
		x, err := c.cadDrawStage(dir, []string{"/etc/fonts", "/usr/share/fonts", "/usr/share/poppler"}, []string{"pdfinfo", "pdftoppm"})
		if err != nil {
			return err
		}
		stages[i] = x
		p := strconv.Itoa(pages[i])
		info, _, err := x.runBounded(ctx, cadOutputLimit, "pdfinfo", "-f", p, "-l", p, "-box", filepath.Join(dir, "input.pdf"))
		if err != nil {
			return fmt.Errorf("%w: read PDF page %s: %w", ErrCADUnreadable, p, err)
		}
		length, err := pdfPageLength(info, pages[i])
		if err != nil {
			return err
		}
		longest = max(longest, length)
	}
	// Use one DPI for both sheets, including when their CropBoxes differ.
	r.DPI = 72 * (drawingSide - 2) / longest
	for i, dir := range dirs {
		p := strconv.Itoa(pages[i])
		size := strconv.Itoa(drawingSide + 1)
		_, _, err := stages[i].runBounded(ctx, cadOutputLimit, "pdftoppm", "-f", p, "-l", p, "-singlefile", "-cropbox", "-r", strconv.FormatFloat(r.DPI, 'f', 8, 64), "-W", size, "-H", size, "-png", filepath.Join(dir, "input.pdf"), filepath.Join(dir, "sheet"))
		if err != nil {
			return fmt.Errorf("%w: render PDF page %s: %w", ErrCADUnreadable, p, err)
		}
	}
	return nil
}

func (c CADConverter) dxfSheets(ctx context.Context, dirs [2]string, r *drawingReport) error {
	st := newCADStager(nil, OperationRender, "dxf", "png")
	var rawUnit string
	for i, dir := range dirs {
		draft := filepath.Join(dir, cadMeasureDraftName)
		if _, err := c.dxfDrawing(ctx, dir, filepath.Join(dir, "input.dxf"), "", draft, "", st); err != nil {
			return err
		}
		m, err := parseCADMeasureDraft(draft)
		if err != nil || m.Format != "dxf" || len(m.BBox.Min) < 2 || len(m.BBox.Max) < 2 {
			return ErrCADMeasurementsInvalid
		}
		lo, hi := m.BBox.Min, m.BBox.Max
		if i == 0 {
			r.Unit, rawUnit = m.DeclaredUnit, m.DeclaredUnitRaw
			r.Frame = []float64{lo[0], lo[1], hi[0], hi[1]}
		} else {
			if m.DeclaredUnit != r.Unit || m.DeclaredUnitRaw != rawUnit {
				return fmt.Errorf("%w: DXF units differ", ErrCADUnreadable)
			}
			for j := range 2 {
				r.Frame[j] = min(r.Frame[j], lo[j])
				r.Frame[2+j] = max(r.Frame[2+j], hi[j])
			}
		}
	}
	for _, dir := range dirs {
		d, err := c.dxfDrawing(ctx, dir, filepath.Join(dir, "input.dxf"), "", "", "", st, r.Frame...)
		if err != nil {
			return err
		}
		box, err := CADDrawingLetterbox(d.render.WidthMM, d.render.HeightMM, drawingSide)
		if err != nil {
			return ErrCADSVGRejected
		}
		out := filepath.Join(dir, "sheet.png")
		if err := cadDXFClear(out); err != nil {
			return err
		}
		if err := c.rsvgStage(ctx, dir, out, "-b", "white", "-w", strconv.Itoa(box.Width), "-h", strconv.Itoa(box.Height), "-o", out, filepath.Join(dir, cadDXFCleanName)); err != nil {
			return err
		}
	}
	return nil
}

func readSheet(name string) (*image.Gray, error) {
	f, _, err := OpenJobFile(name)
	if err != nil {
		return nil, ErrCADRenderRejected
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 20<<20))
	if err != nil {
		return nil, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(body))
	if err != nil || max(cfg.Width, cfg.Height) > drawingSide {
		return nil, ErrCADRenderRejected
	}
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, ErrCADRenderRejected
	}
	sheet := image.NewGray(img.Bounds())
	draw.Draw(sheet, sheet.Rect, img, image.Point{}, draw.Src)
	return sheet, nil
}

func projections(img *image.Gray) ([]int, []int, image.Rectangle) {
	xs, ys := make([]int, img.Rect.Dx()), make([]int, img.Rect.Dy())
	var ink image.Rectangle
	for y := range ys {
		for x := range xs {
			if img.GrayAt(x, y).Y < 235 {
				xs[x]++
				ys[y]++
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return xs, ys, ink
}

// Cross-correlate horizontal and vertical ink projections separately.
// Prefer zero, then the smallest shift when a pattern repeats.
func projectionShift(a, b []int) int {
	var best int64
	shift := 0
	for delta := 1 - len(b); delta < len(a); delta++ {
		var score int64
		for j := max(0, -delta); j < min(len(b), len(a)-delta); j++ {
			score += int64(a[j+delta]) * int64(b[j])
		}
		if score > best || score == best && absShift(delta) < absShift(shift) {
			best, shift = score, delta
		}
	}
	return shift
}
func absShift(n int) int { return max(n, -n) }

func overlap(a, b *image.Gray, delta image.Point) int {
	box := a.Rect.Intersect(b.Rect.Add(delta))
	score := 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if a.GrayAt(x, y).Y < 235 && b.GrayAt(x-delta.X, y-delta.Y).Y < 235 {
				score++
			}
		}
	}
	return score
}

func registration(a, b *image.Gray, canvas image.Rectangle) image.Point {
	ax, ay, _ := projections(a)
	bx, by, ink := projections(b)
	d := image.Pt(projectionShift(ax, bx), projectionShift(ay, by))
	if d == (image.Point{}) || !ink.Add(d).In(canvas) {
		return image.Point{}
	}
	// Reject ambiguous translations or moves that would clip revision ink.
	if overlap(a, b, d) <= overlap(a, b, image.Point{}) {
		return image.Point{}
	}
	return d
}

// Translation is integer-valued. Tolerate a one-pixel rasterization fringe
// only when registration was requested, retaining exact default comparisons.
func nearInk(img *image.Gray, x, y int) bool {
	for j := max(y-1, 0); j <= min(y+1, img.Rect.Max.Y-1); j++ {
		for i := max(x-1, 0); i <= min(x+1, img.Rect.Max.X-1); i++ {
			if img.GrayAt(i, j).Y < 235 {
				return true
			}
		}
	}
	return false
}

func compareSheets(a, b *image.Gray, r drawingReport) ([][]byte, error) {
	box := a.Rect.Union(b.Rect)
	r.Width, r.Height = box.Dx(), box.Dy()
	var shift image.Point
	if r.Align {
		shift = registration(a, b, box)
	}
	r.DX, r.DY = shift.X, shift.Y
	pair := image.NewGray(image.Rect(0, 0, 2*r.Width, r.Height))
	draw.Draw(pair, pair.Rect, image.White, image.Point{}, draw.Src)
	draw.Draw(pair, box, a, image.Point{}, draw.Src)
	draw.Draw(pair, box.Add(image.Pt(r.Width, 0)), b, shift.Mul(-1), draw.Src)
	overlay := image.NewRGBA(box)
	for y := range r.Height {
		for x := range r.Width {
			old, next := pair.GrayAt(x, y).Y, pair.GrayAt(x+r.Width, y).Y
			var pixel color.RGBA
			switch {
			case old < 235 && next >= 235 && (!r.Align || !nearInk(b, x-shift.X, y-shift.Y)):
				r.Removed++
				pixel = color.RGBA{220, 52, 61, 255}
			case next < 235 && old >= 235 && (!r.Align || !nearInk(a, x, y)):
				r.Added++
				pixel = color.RGBA{0, 145, 104, 255}
			default:
				if old < 235 {
					r.Common++
				}
				v := uint8(80 + int(min(old, next))*175/255)
				pixel = color.RGBA{v, v, v, 255}
			}
			overlay.SetRGBA(x, y, pixel)
		}
	}
	r.Changed = r.Added+r.Removed > 0
	report, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var main, preview bytes.Buffer
	if err := png.Encode(&main, overlay); err != nil {
		return nil, err
	}
	if err := png.Encode(&preview, pair); err != nil {
		return nil, err
	}
	return [][]byte{main.Bytes(), report, preview.Bytes()}, nil
}
