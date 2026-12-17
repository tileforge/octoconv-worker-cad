package convert

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

// Both kernels work in mm. Analytic mass properties should agree much more
// closely than the display mesh, which approximates curved surfaces.
const (
	cadStepAnalyticTolerance = 0.001 // relative, per solid
	cadStepDisplayTolerance  = 0.01
	cadStepBoundToleranceMM  = 0.1
	cadStepMaxBodies         = 1024
)

type cadStepBody struct {
	Volume    float64 `json:"volume"`
	Area      float64 `json:"area"`
	Triangles int     `json:"triangles,omitempty"`
}

type cadStepReference struct {
	Draft  cadMeasureDraft `json:"draft"`
	Bodies []cadStepBody   `json:"bodies"`
}

func (c CADConverter) stepRetryAllowed(format string, o CADOpts) bool {
	return c.stepFallback && format == "step" && o.Quality == CADQualityStd &&
		!o.usesSourceColors() && len(o.BodySurfaces) == 0
}

func stepClose(a, b, relative float64) bool {
	return a > 0 && b > 0 && math.Abs(a-b) <= b*relative
}

func (r *cadStepReference) complete() bool {
	if r == nil || len(r.Bodies) == 0 || len(r.Bodies) > cadStepMaxBodies {
		return false
	}
	d := r.Draft
	n := len(r.Bodies)
	if d.Format != measurements.FormatSTEP || d.Solids == nil || d.ClosedSolids == nil ||
		*d.Solids != n || *d.ClosedSolids != n || len(d.Bodies) != n ||
		d.NullReason != "" || d.Volume == nil || d.Area == nil || d.DeclaredUnitRaw != "" {
		return false
	}
	doc, err := buildCADMeasurements(d, "")
	if err != nil || doc.UnitSource != measurements.SourceDeclared {
		return false
	}
	var volume, area float64
	for _, b := range r.Bodies {
		if b.Volume <= 0 || b.Area <= 0 {
			return false
		}
		volume += b.Volume
		area += b.Area
	}
	return stepClose(volume, *d.Volume, 1e-9) && stepClose(area, *d.Area, 1e-9)
}

func (v cadVerdict) canRetryStep() bool {
	return v.Verdict == "incomplete" && (v.Reason == "mesh_status" || v.Reason == "face_not_triangulated") &&
		v.Triangles == 0 && v.StepReference.complete()
}

// Share the original stage deadline. The second process cannot raise the
// input or triangle ceilings and receives no Python or OCP sandbox grants.
func (c CADConverter) stepStage(ctx, stageCtx context.Context, timeout time.Duration, jobDir, src string, mesh *os.File, count int) (cadVerdict, error) {
	x, err := c.cadStage(jobDir, nil, []string{"cad-step"})
	if err != nil {
		return cadVerdict{}, err
	}
	x.files = []*os.File{mesh}
	out, cpu, err := x.runBounded(stageCtx, cadOutputLimit, "cad-step", strconv.Itoa(CADMaxSTEPBytes),
		strconv.Itoa(CADMaxRenderTriangles), strconv.Itoa(count), src)
	return classifyCADStage(cadStageMesh, ctx, stageCtx, timeout, out, cpu, err)
}

func (c CADConverter) retryStep(ctx, stageCtx context.Context, timeout time.Duration, jobDir, src string, mesh *os.File, ref *cadStepReference) (cadVerdict, error) {
	v, err := c.stepStage(ctx, stageCtx, timeout, jobDir, src, mesh, len(ref.Bodies))
	if err != nil {
		return v, fmt.Errorf("cad step retry: %w", err)
	}
	if len(v.StepBodies) != len(ref.Bodies) || v.StepReference != nil {
		return cadVerdict{}, fmt.Errorf("%w: incomplete STEP assembly", ErrCADUnreadable)
	}
	// The original reference stays in the parent, invisible to the retry.
	v.retryReference = ref
	return v, nil
}

// Check exactly the triangles in the sealed buffer, in occurrence order.
// Reordered or missing bodies are rejected even when totals happen to match.
func (v cadVerdict) checkStepMesh(ctx context.Context, mesh *os.File, bounds stlBounds) error {
	ref := v.retryReference
	if ref == nil || len(v.StepBodies) != len(ref.Bodies) || !stepBoundsMatch(bounds, ref.Draft.BBox) {
		return errors.New("assembly bounds differ")
	}
	left := v.Triangles
	stream := bufio.NewReaderSize(io.NewSectionReader(mesh, 0, int64(left)*36), 128*1024)
	for i, body := range v.StepBodies {
		want := ref.Bodies[i]
		if body.Triangles < 4 || body.Triangles > left ||
			!stepClose(body.Volume, want.Volume, cadStepAnalyticTolerance) ||
			!stepClose(body.Area, want.Area, cadStepAnalyticTolerance) {
			return fmt.Errorf("body %d has inconsistent analytic properties", i)
		}
		actual, box, err := measureStepMesh(ctx, stream, body.Triangles)
		if err != nil {
			return err
		}
		if !stepBoundsMatch(box, ref.Draft.Bodies[i].BBox) ||
			!stepClose(actual.Volume, want.Volume, cadStepDisplayTolerance) ||
			!stepClose(actual.Area, want.Area, cadStepDisplayTolerance) {
			return fmt.Errorf("body %d has inconsistent display geometry", i)
		}
		left -= body.Triangles
	}
	if left != 0 {
		return errors.New("unassigned STEP triangles")
	}
	return nil
}

func stepBoundsMatch(got stlBounds, want measurements.BBox) bool {
	if len(want.Min) != 3 || len(want.Max) != 3 {
		return false
	}
	for i := range 3 {
		span := want.Max[i] - want.Min[i]
		tol := min(cadStepBoundToleranceMM, span*cadStepDisplayTolerance)
		if span <= 0 || math.Abs(got.Min[i]-want.Min[i]) > tol || math.Abs(got.Max[i]-want.Max[i]) > tol {
			return false
		}
	}
	return true
}

// Vertices have already passed validateRenderMesh. Integrate relative to
// a point on this body to preserve precision far from the global origin.
func measureStepMesh(ctx context.Context, r io.Reader, count int) (cadStepBody, stlBounds, error) {
	var raw [36]byte
	var origin [3]float64
	var box stlBounds
	var mass cadStepBody
	for i := range count {
		if i%4096 == 0 && ctx.Err() != nil {
			return mass, box, ctx.Err()
		}
		if _, err := io.ReadFull(r, raw[:]); err != nil {
			return mass, box, err
		}
		var p [3][3]float64
		for j := range 3 {
			for k := range 3 {
				x := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[12*j+4*k:])))
				if i == 0 && j == 0 {
					origin[k], box.Min[k], box.Max[k] = x, x, x
				}
				box.Min[k] = min(x, box.Min[k])
				box.Max[k] = max(x, box.Max[k])
				p[j][k] = x - origin[k]
			}
		}
		a, b, c := p[0], p[1], p[2]
		for k := range 3 {
			b[k] -= a[k]
			c[k] -= a[k]
		}
		x, y, z := b[1]*c[2]-b[2]*c[1], b[2]*c[0]-b[0]*c[2], b[0]*c[1]-b[1]*c[0]
		mass.Area += math.Sqrt(x*x+y*y+z*z) / 2
		mass.Volume += (a[0]*x + a[1]*y + a[2]*z) / 6
	}
	return mass, box, nil
}

// Keep measurements and unit provenance from the CAD input. Only replace
// the triangle count after both the reference and the mesh have passed.
func (v cadVerdict) saveStepDraft(ctx context.Context, mesh *os.File, bounds stlBounds, path string) error {
	if err := v.checkStepMesh(ctx, mesh, bounds); err != nil {
		return fmt.Errorf("cad step retry: %w: %w", ErrCADUnreadable, err)
	}
	draft := v.retryReference.Draft
	draft.Triangles = v.Triangles
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(draft); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (c CADConverter) preflightStep(ctx context.Context, dir, inside, outside, draftPath string) error {
	d, err := parseCADMeasureDraft(draftPath)
	if err != nil {
		return err
	}
	if d.Volume == nil || d.Area == nil {
		return errors.New("missing STEP fixture properties")
	}
	r := &cadStepReference{Draft: d, Bodies: []cadStepBody{{Volume: *d.Volume, Area: *d.Area}}}
	if !r.complete() {
		return errors.New("incomplete STEP reference")
	}
	mesh, err := newRenderMesh(dir)
	if err != nil {
		return err
	}
	defer mesh.Close()
	v, err := c.retryStep(ctx, ctx, c.meshTimeout(), dir, inside, mesh, r)
	if err != nil {
		return err
	}
	box, err := validateRenderMesh(mesh, v.Triangles, false)
	if err != nil {
		return err
	}
	if err := v.checkStepMesh(ctx, mesh, box); err != nil {
		return err
	}

	denied, err := newRenderMesh(dir)
	if err != nil {
		return err
	}
	defer denied.Close()
	v, err = c.stepStage(ctx, ctx, c.meshTimeout(), dir, outside, denied, 1)
	if !errors.Is(err, ErrCADUnreadable) || v.Reason != "read_failed" {
		return fmt.Errorf("expected STEP outside-file refusal, got %q (%v)", v.Reason, err)
	}
	info, err := denied.Stat()
	if err != nil {
		return err
	}
	if info.Size() != 0 {
		return errors.New("denied STEP retry wrote mesh data")
	}
	return nil
}
