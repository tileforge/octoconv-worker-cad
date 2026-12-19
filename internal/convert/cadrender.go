package convert

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

const cadMeasureDraftName = "measure.json"

type cadRenderSource struct {
	layout         *cadDimensionLayout
	segments       int
	preflightCache string // Set only for the embedded startup fixture.
	mesh           *os.File
	path           string // Standalone renderer and filesystem denial preflight.
}

func validateRenderMesh(mesh *os.File, triangles int, withStyles bool) (stlBounds, error) {
	const stride = 3 * 3 * 4
	if triangles > CADMaxRenderTriangles {
		return stlBounds{}, fmt.Errorf("cad: %w: %d render triangles", ErrCADTooComplex, triangles)
	}
	if err := sealRenderMesh(mesh); err != nil {
		return stlBounds{}, fmt.Errorf("cad: seal preview mesh: %w", err)
	}
	stat, err := mesh.Stat()
	if err != nil {
		return stlBounds{}, fmt.Errorf("cad: stat preview mesh: %w", err)
	}
	// With source colors the XYZ plane is followed by one sRGB triplet and
	// a style byte per triangle. The vertex scanner only reads XYZ.
	size := int64(triangles) * stride
	if withStyles {
		size += int64(triangles) * 4
	}
	if triangles < 1 || stat.Size() != size {
		return stlBounds{}, fmt.Errorf("cad: %w: %d mesh bytes for %d triangles", ErrCADEmptyResult, stat.Size(), triangles)
	}
	_, bounds, err := scanTriangles(io.NewSectionReader(mesh, 0, int64(triangles)*stride), int64(triangles), stride, 0)
	return bounds, err
}

func validatePreviewGeometry(mesh *os.File, v cadVerdict, format string, o CADOpts) (stlBounds, error) {
	styled := o.Color == CADColorSource || len(o.BodySurfaces) > 0
	if v.Segments == 0 {
		return validateRenderMesh(mesh, v.Triangles, styled)
	}
	if format != "iges" || v.Triangles != 0 || v.Segments < 1 || v.Segments > 262144 || styled {
		return stlBounds{}, fmt.Errorf("cad: %w: invalid wire verdict", ErrCADEmptyResult)
	}
	if err := sealRenderMesh(mesh); err != nil {
		return stlBounds{}, err
	}
	info, err := mesh.Stat()
	if err != nil {
		return stlBounds{}, err
	}
	if info.Size() != int64(v.Segments)*24 {
		return stlBounds{}, fmt.Errorf("cad: %w: invalid segment buffer", ErrCADEmptyResult)
	}
	_, box, err := scanPrimitives(io.NewSectionReader(mesh, 0, info.Size()), int64(v.Segments), 24, 0, 2)
	return box, err
}

type CADRenderConverter struct{ CADConverter }

func (CADRenderConverter) Operation() string { return OperationRender }

func (CADRenderConverter) Pairs() []Pair {
	return []Pair{{From: "step", To: "png"}, {From: "iges", To: "png"}, {From: "stl", To: "png"}}
}

func CADMeasurementsPath(outPath string) string {
	return outPath + ".measurements.json"
}

func (c CADRenderConverter) Convert(ctx context.Context, inPath, outPath string, opts map[string]any) error {
	return c.ConvertWithStages(ctx, inPath, outPath, opts, nil)
}

func (c CADRenderConverter) ConvertWithStages(ctx context.Context, inPath, outPath string, opts map[string]any, sink StageSink) (err error) {
	parsed, err := CADOptsFromMap(opts)
	if err != nil {
		return fmt.Errorf("cad: %w", err)
	}
	format := NormalizeFormat(filepath.Ext(inPath))
	target := NormalizeFormat(filepath.Ext(outPath))
	if (format != "step" && format != "iges" && format != "stl") || target != "png" {
		return fmt.Errorf("cad: unsupported render %s -> %s", format, target)
	}
	if err := ValidateCADApplicability(EngineCAD, OperationRender, format, target, parsed); err != nil {
		return fmt.Errorf("cad: %w", err)
	}
	o := parsed.Resolved()
	st := newCADStager(sink, OperationRender, format, "png")

	info, err := os.Stat(inPath)
	if err != nil {
		return fmt.Errorf("cad: stat input: %w", err)
	}
	if ceiling := cadMaxBytes(format); info.Size() > ceiling {
		return fmt.Errorf("cad: %w: %s input is %d bytes against a %d-byte ceiling", ErrCADInputTooLarge, format, info.Size(), ceiling)
	}

	jobDir := filepath.Dir(outPath)
	draftPath := filepath.Join(jobDir, cadMeasureDraftName)
	sidecar := CADMeasurementsPath(outPath)
	defer func() {
		if err != nil {
			os.Remove(sidecar)
		}
	}()

	if format != "stl" {
		st.enter(cadStageGuard)
		if _, err := c.guardStage(ctx, jobDir, format, inPath); err != nil {
			return err
		}
	}
	c.reuse = c.reuse.lookup(format, inPath, o, c.stepFallback)
	st.enter(cadStageMesh)
	mesh, verdict, err := c.preparePreviewMesh(ctx, jobDir, format, inPath, o, draftPath, parsed.Quality == "")
	if err != nil {
		return err
	}
	defer mesh.Close()
	triangles := verdict.Triangles
	meshBounds, err := validatePreviewGeometry(mesh, verdict, format, o)
	if err != nil {
		return err
	}

	if verdict.retryReference != nil {
		if err := verdict.saveStepDraft(ctx, mesh, meshBounds, draftPath); err != nil {
			return err
		}
	}
	draft, err := parseCADMeasureDraft(draftPath)
	if err != nil {
		return fmt.Errorf("cad: %w: %v", ErrCADMeasurementsInvalid, err)
	}
	if draft.Segments != verdict.Segments {
		return fmt.Errorf("cad: %w: segment count mismatch", ErrCADMeasurementsInvalid)
	}
	if verdict.Segments > 0 {
		if draft.Format != "iges" || draft.Solids == nil || *draft.Solids != 0 || draft.ClosedSolids == nil || *draft.ClosedSolids != 0 ||
			draft.Volume != nil || draft.Area != nil || draft.NullReason != measurements.ReasonNoSolids {
			return fmt.Errorf("cad: %w: invalid wire measurements", ErrCADMeasurementsInvalid)
		}
	}
	if draft.Triangles != triangles {
		return fmt.Errorf("cad: %w: the measurements count %d triangles, the mesh holds %d", ErrCADMeasurementsInvalid, draft.Triangles, triangles)
	}
	for _, surface := range o.BodySurfaces {
		if surface.Body >= len(draft.Bodies) {
			return fmt.Errorf("cad: body %d is outside the model's %d solids", surface.Body, len(draft.Bodies))
		}
	}
	if cadZeroExtent(draft.BBox) {
		return fmt.Errorf("cad: %w: the model has no extent", ErrCADEmptyResult)
	}
	doc, err := buildCADMeasurements(draft, o.AssumeUnit)
	if err != nil {
		return fmt.Errorf("cad: %w: %v", ErrCADMeasurementsInvalid, err)
	}

	renderDeadline := time.Now().Add(c.renderTimeout())
	st.enter(cadStageRender)
	source := cadRenderSource{mesh: mesh, segments: verdict.Segments}
	if o.Progressive && (c.reuse == nil || c.reuse.hit == nil) {
		if publisher, ok := sink.(previewPublisher); ok {
			// Keep the stage notification in the original IGES budget, but
			// exclude optional drawing and delivery, including failed drafts.
			// The parent context still caps the entire attempt.
			draftStart := time.Now()
			c.renderPreviewDraft(ctx, jobDir, source, o, publisher)
			renderDeadline = renderDeadline.Add(time.Since(draftStart))
		}
	}
	if *o.Dimensions {
		source.layout, err = newCADDimensionLayout(doc, o)
		if err != nil {
			return err
		}
	}
	camera, err := c.renderStage(ctx, jobDir, source, outPath, o)
	if err != nil {
		return err
	}

	st.enter(cadStageJudge)
	viewport := source.layout.viewport(camera, meshBounds, *o.Size)
	model, facts, err := readCADPreview(outPath, o, viewport)
	if triangles > 0 && retryIGESView(format, parsed.View, err, facts, o.Background) {
		camera, model, err = c.recoverIGESView(ctx, renderDeadline, source, triangles, meshBounds, jobDir, outPath, o, camera.view, err)
	}
	if err != nil {
		if verdict.Segments == 0 || !facts.matchesOutline(model, o.Background, viewport, mesh, verdict.Segments, meshBounds, camera.projection) {
			return err
		}
	}

	if *o.Dimensions {
		_, _, factor, factorErr := cadUnitFor(draft, o.AssumeUnit)
		if factorErr != nil {
			return fmt.Errorf("cad: %w: %v", ErrCADMeasurementsInvalid, factorErr)
		}
		o.View = camera.view
		annotated, err := source.layout.annotate(model, meshBounds, doc, o, factor, camera.projection)
		if err != nil {
			return fmt.Errorf("cad: annotate dimensions: %w", err)
		}
		encoded, err := cadEncodeDimensions(annotated)
		if err != nil {
			return fmt.Errorf("cad: encode dimensions: %w", err)
		}
		if err := writeNewFile(outPath, encoded, 0o600); err != nil {
			return fmt.Errorf("cad: write dimensions: %w", err)
		}
	}

	body, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("cad: %w: %v", ErrCADMeasurementsInvalid, err)
	}
	if err := writeNewFile(sidecar, body, 0o600); err != nil {
		return fmt.Errorf("cad: write measurements: %w", err)
	}
	c.reuse.save(ctx, mesh, draft, verdict)
	return nil
}

func cadZeroExtent(b measurements.BBox) bool {
	for i := range b.Min {
		if i < len(b.Max) && b.Max[i]-b.Min[i] > 0 {
			return false
		}
	}
	return true
}

// Annotation uses the view and projection from the same VTK camera.
type cadCamera struct {
	view       string
	projection cadProjection
}

func (c CADRenderConverter) renderStage(ctx context.Context, jobDir string, source cadRenderSource, outPath string, o CADOpts) (cadCamera, error) {
	x, err := c.cadStage(jobDir, cadRenderReadOnly, cadRenderEngines)
	if err != nil {
		return cadCamera{}, err
	}
	cache := source.preflightCache
	if cache == "" && c.shaders != nil {
		cache = c.shaders.install(jobDir)
		if cache != "" {
			defer os.RemoveAll(cache)
		}
	}
	if cache != "" {
		x.env = append(x.env, "MESA_DISK_CACHE_SINGLE_FILE=1", "MESA_SHADER_CACHE_DIR="+cache)
	}
	timeout := c.renderTimeout()
	stageCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{
		"--view", o.View,
		"--size", strconv.Itoa(*o.Size),
		"--background", o.Background,
		"--render-mode", o.RenderMode,
		"--material", o.Material,
		"--color", o.Color,
		"--finish", o.Finish,
	}
	if len(o.BodySurfaces) > 0 {
		raw, err := json.Marshal(o.BodySurfaces)
		if err != nil {
			return cadCamera{}, fmt.Errorf("cad: encode body surfaces: %w", err)
		}
		args = append(args, "--body-surfaces", string(raw))
	}
	// A frame that gets dimension labels will be encoded again in Go.
	if *o.Dimensions {
		args = append(args, "--compression", "2")
		if source.layout != nil && source.layout.technical {
			args = append(args, "--dimension-fit")
			for _, span := range source.layout.fit() {
				args = append(args, strconv.FormatFloat(span, 'f', -1, 64))
			}
		}
	}
	if source.segments > 0 {
		args = append(args, "--segments", strconv.Itoa(source.segments))
	}
	if source.mesh != nil {
		x.files = []*os.File{source.mesh}
		args = append(args, "--mesh-fd", "3")
	} else {
		args = append(args, source.path)
	}
	args = append(args, outPath)
	out, cpu, err := x.runBounded(stageCtx, cadOutputLimit, "cad-render", args...)
	v, err := classifyCADStage(cadStageRender, ctx, stageCtx, timeout, out, cpu, err)
	if err != nil {
		return cadCamera{}, err
	}
	if v.Segments != source.segments || (v.Segments != 0 && v.Triangles != 0) {
		return cadCamera{}, fmt.Errorf("cad render: %w: inconsistent segment count", ErrCADRenderRejected)
	}
	validView := cadViews[v.View] && v.View != CADViewAuto && (o.View == CADViewAuto || v.View == o.View)
	if !validView || v.Size != *o.Size || v.Background != o.Background {
		return cadCamera{}, fmt.Errorf("cad render: %w: the renderer reported view %q size %d background %q, the request was %q %d %q",
			ErrCADRenderRejected, v.View, v.Size, v.Background, o.View, *o.Size, o.Background)
	}
	camera := cadCamera{view: v.View}
	if *o.Dimensions || source.segments > 0 {
		camera.projection, err = parseCADProjection(v.Projection)
	}
	return camera, err
}

// Each VTK row maps (X, Y, Z) offsets from the mesh center and a constant
// to one normalized PNG coordinate (right, down).
type cadProjection [2][4]float64

func parseCADProjection(raw json.RawMessage) (cadProjection, error) {
	invalid := fmt.Errorf("cad render: %w: invalid camera projection", ErrCADRenderRejected)
	// Fixed-size arrays would silently pad short rows and discard extra values.
	// Pointers also distinguish explicit nulls from zero coefficients.
	var rows [][]*float64
	var p cadProjection
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != len(p) {
		return cadProjection{}, invalid
	}
	var scale [2]float64
	for i, row := range rows {
		if len(row) != len(p[i]) {
			return cadProjection{}, invalid
		}
		for j, value := range row {
			if value == nil {
				return cadProjection{}, invalid
			}
			p[i][j] = *value
		}
		scale[i] = math.Hypot(math.Hypot(p[i][0], p[i][1]), p[i][2])
		if scale[i] == 0 || math.IsInf(scale[i], 0) || p[i][3] < 0 || p[i][3] > 1 {
			return cadProjection{}, invalid
		}
	}
	// A parallel camera on a square viewport has perpendicular, equally
	// scaled screen axes. Normalize before multiplying for extreme model sizes.
	var dot float64
	for i := range 3 {
		dot += (p[0][i] / scale[0]) * (p[1][i] / scale[1])
	}
	if math.Abs(dot) > 1e-9 || math.Abs(scale[0]/scale[1]-1) > 1e-9 {
		return cadProjection{}, invalid
	}
	return p, nil
}
