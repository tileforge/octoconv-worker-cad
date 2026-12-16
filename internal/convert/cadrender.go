package convert

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

const cadMeasureDraftName = "measure.json"

type cadRenderSource struct {
	mesh *os.File
	path string // Standalone renderer and filesystem denial preflight.
}

func validateRenderMesh(mesh *os.File, triangles int) (stlBounds, error) {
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
	if triangles < 1 || stat.Size() != int64(triangles)*stride {
		return stlBounds{}, fmt.Errorf("cad: %w: %d mesh bytes for %d triangles", ErrCADEmptyResult, stat.Size(), triangles)
	}
	_, bounds, err := scanTriangles(io.NewSectionReader(mesh, 0, stat.Size()), int64(triangles), stride, 0)
	return bounds, err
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
	st.enter(cadStageMesh)
	mesh, err := newRenderMesh(jobDir)
	if err != nil {
		return fmt.Errorf("cad: create preview mesh: %w", err)
	}
	defer mesh.Close()
	verdict, err := c.previewMeshStage(ctx, jobDir, format, inPath, o.Quality, draftPath, mesh)
	if err != nil {
		return err
	}
	triangles := verdict.Triangles
	meshBounds, err := validateRenderMesh(mesh, triangles)
	if err != nil {
		return err
	}

	draft, err := parseCADMeasureDraft(draftPath)
	if err != nil {
		return fmt.Errorf("cad: %w: %v", ErrCADMeasurementsInvalid, err)
	}
	if draft.Triangles != triangles {
		return fmt.Errorf("cad: %w: the measurements count %d triangles, the mesh holds %d", ErrCADMeasurementsInvalid, draft.Triangles, triangles)
	}
	if cadZeroExtent(draft.BBox) {
		return fmt.Errorf("cad: %w: the model has no extent", ErrCADEmptyResult)
	}
	doc, err := buildCADMeasurements(draft, o.AssumeUnit)
	if err != nil {
		return fmt.Errorf("cad: %w: %v", ErrCADMeasurementsInvalid, err)
	}

	st.enter(cadStageRender)
	if err := c.renderStage(ctx, jobDir, cadRenderSource{mesh: mesh}, outPath, o); err != nil {
		return err
	}

	st.enter(cadStageJudge)
	f, _, err := OpenJobFile(outPath)
	if err != nil {
		return fmt.Errorf("cad: %w: no image at %s: %v", ErrCADRenderRejected, outPath, err)
	}
	model, _, err := cadJudgeFrame(f, *o.Size, o.Background)
	f.Close()
	if err != nil {
		return err
	}

	if *o.Dimensions {
		_, _, factor, factorErr := cadUnitFor(draft, o.AssumeUnit)
		if factorErr != nil {
			return fmt.Errorf("cad: %w: %v", ErrCADMeasurementsInvalid, factorErr)
		}
		annotated, err := cadDimensionImage(model, meshBounds, doc, o, factor)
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

func (c CADRenderConverter) renderStage(ctx context.Context, jobDir string, source cadRenderSource, outPath string, o CADOpts) error {
	x, err := c.cadStage(jobDir, cadRenderReadOnly, cadRenderEngines)
	if err != nil {
		return err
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
	// A frame that gets dimension labels will be encoded again in Go.
	if *o.Dimensions {
		args = append(args, "--compression", "2")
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
		return err
	}
	if v.View != o.View || v.Size != *o.Size || v.Background != o.Background {
		return fmt.Errorf("cad render: %w: the renderer reported view %q size %d background %q, the request was %q %d %q",
			ErrCADRenderRejected, v.View, v.Size, v.Background, o.View, *o.Size, o.Background)
	}
	return nil
}
