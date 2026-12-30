package drawing

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
)

// All geometry and stroke widths are in paper millimetres. Both formats
// use the same paths and placement, including the dimension witnesses.
type pen struct {
	color  string
	width  float64
	dashed bool
}

var (
	outline   = pen{"192b38", 0.32, false}
	invisible = pen{"738491", 0.18, true}
	frame     = pen{"385060", 0.25, false}
	gridLine  = pen{"c5d2d8", 0.15, false}
	dimension = pen{"04726d", 0.20, false}
)

type document struct {
	w, h float64
	svg  bool
	body bytes.Buffer
}

func (d *document) write(format string, args ...any) { fmt.Fprintf(&d.body, format, args...) }
func (d *document) path(p pen, lines []Segment) {
	if len(lines) == 0 {
		return
	}
	if d.svg {
		d.write(`<path fill="none" stroke="#%s" stroke-width="%.2f"`, p.color, p.width)
		if p.dashed {
			d.write(` stroke-dasharray="1.5 0.8"`)
		}
		d.write(` d="`)
	} else {
		d.write("%s RG %.2f w ", rgb(p.color), p.width)
		if p.dashed {
			d.write("[1.5 0.8] 0 d\n")
		} else {
			d.write("[] 0 d\n")
		}
	}
	for i, l := range lines {
		if d.svg {
			d.write("M%.4f %.4fL%.4f %.4f", l[0][0], l[0][1], l[1][0], l[1][1])
		} else {
			if i > 0 && i%1024 == 0 {
				d.write("S\n")
			}
			d.write("%.4f %.4f m %.4f %.4f l\n", l[0][0], l[0][1], l[1][0], l[1][1])
		}
	}
	if d.svg {
		d.write("\"/>\n")
	} else {
		d.write("S\n")
	}
}
func (d *document) line(p pen, x, y, u, v float64) { d.path(p, []Segment{{{x, y, 0}, {u, v, 0}}}) }
func rgb(c string) string {
	n, _ := strconv.ParseUint(c, 16, 32)
	return fmt.Sprintf("%.4f %.4f %.4f", float64(n>>16)/255, float64(n>>8&255)/255, float64(n&255)/255)
}

// Labels come only from controlled ASCII tokens and formatted numbers.
func (d *document) text(x, y, size float64, label, color string, bold, vertical bool) {
	if d.svg {
		weight := 400
		if bold {
			weight = 700
		}
		d.write(`<text transform="translate(%.3f %.3f)`, x, y)
		if vertical {
			d.write(" rotate(-90)")
		}
		d.write(`" font-size="%.2f" fill="#%s" font-weight="%d">%s</text>`+"\n", size, color, weight, html.EscapeString(label))
		return
	}
	matrix, font := "1 0 0 -1", "F1"
	if vertical {
		matrix = "0 -1 -1 0"
	}
	if bold {
		font = "F2"
	}
	label = strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(label)
	d.write("%s rg BT /%s %.2f Tf %s %.3f %.3f Tm (%s) Tj ET\n", rgb(color), font, size, matrix, x, y, label)
}

const ptPerMM = 72 / 25.4

func (d *document) finish() ([]byte, error) {
	var out bytes.Buffer
	if d.svg {
		fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%.0fmm" height="%.0fmm" viewBox="0 0 %.0f %.0f" font-family="Helvetica,Arial,sans-serif" stroke-linejoin="round" stroke-linecap="round"><rect width="100%%" height="100%%" fill="white"/>`+"\n", d.w, d.h, d.w, d.h)
		out.Write(d.body.Bytes())
		out.WriteString("</svg>\n")
		return out.Bytes(), nil
	}
	var stream bytes.Buffer
	z := zlib.NewWriter(&stream)
	fmt.Fprintf(z, "%.9f 0 0 %.9f 0 %.6f cm 1 J 1 j\n", ptPerMM, -ptPerMM, d.h*ptPerMM)
	if _, err := z.Write(d.body.Bytes()); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, 0, 6)
	object := func(data string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), data)
	}
	object("<< /Type /Catalog /Pages 2 0 R >>")
	object("<< /Type /Pages /Count 1 /Kids [3 0 R] >>")
	object(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.6f %.6f] /Resources << /Font << /F1 4 0 R /F2 5 0 R >> >> /Contents 6 0 R >>", d.w*ptPerMM, d.h*ptPerMM))
	object("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	object("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold >>")
	object(fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", stream.Len(), stream.Bytes()))
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return out.Bytes(), nil
}

func labelMM(value float64) string {
	if value == 0 {
		return "0"
	}
	if value < .001 || value >= 1e6 {
		return strconv.FormatFloat(value, 'g', 4, 64)
	}
	return strconv.FormatFloat(math.Round(value*1000)/1000, 'f', -1, 64)
}

func (d *document) measure(x, y, length, value float64, vertical bool) {
	if length < .01 || value <= 0 {
		return
	}
	// Local u points along the dimension, v away from the part.
	xy := func(u, v float64) (float64, float64) {
		if vertical {
			return x + v, y - u
		}
		return x + u, y + v
	}
	mark := func(a, b, c, e float64) {
		x1, y1 := xy(a, b)
		x2, y2 := xy(c, e)
		d.line(dimension, x1, y1, x2, y2)
	}
	for _, u := range []float64{0, length} {
		mark(u, 1, u, 10.5)
	}
	extra := 0.
	if length < 8 {
		extra = 3.4
	}
	mark(-extra, 9, length+extra, 9)
	for _, s := range []float64{-1, 1} {
		tip := length * (1 - s) / 2
		if extra > 0 {
			s = -s
		}
		mark(tip, 9, tip+2.3*s, 8.5)
		mark(tip, 9, tip+2.3*s, 9.5)
	}
	label := labelMM(value)
	a, b := xy(length/2-float64(len(label))*.89, 7.2)
	d.text(a, b, 3.2, label, dimension.color, true, vertical)
}
