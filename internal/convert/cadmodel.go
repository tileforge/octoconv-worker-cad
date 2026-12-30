package convert

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

const (
	maxModelBytes = 64 << 20
	maxModelParts = 4096
)

func (c CADConverter) exportModel(ctx context.Context, format, input, output string, opts CADOpts, sink StageSink) error {
	if format != "step" && format != "iges" && format != "stl" {
		return fmt.Errorf("cad: unsupported model source %q", format)
	}
	info, err := os.Stat(input)
	if err != nil {
		return err
	}
	if info.Size() > cadMaxBytes(format) {
		return ErrCADInputTooLarge
	}
	dir := filepath.Dir(output)
	st := newCADStager(sink, OperationConvert, format, "glb")
	if format != "stl" {
		st.enter(cadStageGuard)
		if _, err := c.guardStage(ctx, dir, format, input); err != nil {
			return err
		}
	}
	st.enter(cadStageMesh)
	c.modelExport = true
	o := opts.Resolved()
	if format == "step" {
		o.Color = CADColorSource
	}
	mesh, v, err := c.preparePreviewMesh(ctx, dir, format, input, o, filepath.Join(dir, cadMeasureDraftName), opts.Quality == "")
	if err != nil {
		return err
	}
	defer mesh.Close()
	st.enter(cadStageJudge)
	model, err := readModelMesh(ctx, mesh, v, format)
	if err != nil {
		return err
	}
	if format == "step" {
		model.features = v.Features
		model.bom = v.BOM
	}
	return model.writeGLB(ctx, output, format)
}

type modelMesh struct {
	bom      json.RawMessage
	features json.RawMessage
	originMM [3]float64 // shared local origin in source space for comparisons
	xyz      []byte     // Z-up XYZ in millimetres, converted to Y-up metres on export.
	styles   []byte     // sRGB + presence per triangle
	bodies   []byte     // little endian uint32 per triangle
	vertices int        // 3 for triangles, 2 for wire segments
}

func readModelMesh(ctx context.Context, mesh *os.File, v cadVerdict, format string) (modelMesh, error) {
	var m modelMesh
	count, stride := v.Triangles, 36
	m.vertices = 3
	if v.Segments != 0 {
		if format != "iges" || count != 0 || v.Segments < 1 || v.Segments > 262144 {
			return m, ErrCADEmptyResult
		}
		count, stride, m.vertices = v.Segments, 24, 2
	} else if format != "stl" {
		stride = 44
	}
	if count < 1 {
		return m, ErrCADEmptyResult
	}
	if count > CADMaxRenderTriangles || count > maxModelBytes/stride {
		return m, ErrCADTooComplex
	}
	if err := sealRenderMesh(mesh); err != nil {
		return m, err
	}
	info, err := mesh.Stat()
	if err != nil {
		return m, err
	}
	if info.Size() != int64(count*stride) {
		return m, ErrCADEmptyResult
	}
	if err := ctx.Err(); err != nil {
		return m, err
	}
	data := make([]byte, count*stride)
	if _, err := mesh.ReadAt(data, 0); err != nil {
		return m, err
	}
	end := count * m.vertices * 12
	m.xyz = data[:end]
	if stride == 44 {
		m.styles = data[end : end+4*count]
		m.bodies = data[end+4*count:]
	}
	return m, nil
}

func (m modelMesh) body(i int) uint32 {
	if m.bodies == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(m.bodies[i*4:])
}

func (m modelMesh) position(i int) ([3]float32, error) {
	var p [3]float32
	for a, axis := range [3]int{0, 2, 1} {
		f := math.Float32frombits(binary.LittleEndian.Uint32(m.xyz[12*i+4*axis:]))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return p, ErrCADEmptyResult
		}
		p[a] = f / 1000
	}
	p[2] = -p[2]
	return p, nil
}

func writeModelFile(path string, header, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(path)
		}
	}()
	size := 28 + len(header) + len(data)
	if size > maxModelBytes {
		return ErrCADTooComplex
	}
	if err = binary.Write(f, binary.LittleEndian, [5]uint32{0x46546c67, 2, uint32(size), uint32(len(header)), 0x4e4f534a}); err != nil {
		return err
	}
	if _, err = f.Write(header); err != nil {
		return err
	}
	if err = binary.Write(f, binary.LittleEndian, [2]uint32{uint32(len(data)), 0x004e4942}); err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}
