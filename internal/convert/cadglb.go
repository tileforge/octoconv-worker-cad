package convert

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// One non-indexed primitive per solid. Loose faces share their own node.
// Deduplicating by position would lose both hard edges and face colors.
type modelPart struct {
	id                 uint32
	count, start, next int
	low, high          [3]float32
}

func (m modelMesh) writeGLB(ctx context.Context, path, format string) error {
	count := len(m.xyz) / (12 * m.vertices)
	groups := make(map[uint32]*modelPart)
	var parts []*modelPart
	colors := false
	for i := 0; i < count; i++ {
		id := m.body(i)
		if groups[id] == nil {
			if len(parts) >= maxModelParts {
				return ErrCADTooComplex
			}
			groups[id] = &modelPart{id: id}
			parts = append(parts, groups[id])
		}
		groups[id].count += m.vertices
		if m.styles != nil && m.styles[i*4+3] != 0 {
			colors = true
		}
	}
	stride := 12
	if colors {
		stride = 16
	}
	size := stride * m.vertices * count
	if size > maxModelBytes {
		return ErrCADTooComplex
	}
	data := make([]byte, size)
	offset := 0
	for _, p := range parts {
		p.start, p.next = offset, offset
		offset += p.count * stride
	}
	for i := 0; i < count; i++ {
		if i%4096 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		p := groups[m.body(i)]
		rgba := [4]byte{168, 178, 183, 255}
		if colors && m.styles[4*i+3] != 0 {
			for k := 0; k < 3; k++ {
				rgba[k] = linearByte(m.styles[i*4+k])
			}
		}
		for j := 0; j < m.vertices; j++ {
			xyz, err := m.position(i*m.vertices + j)
			if err != nil {
				return err
			}
			if p.next == p.start {
				p.low, p.high = xyz, xyz
			}
			for axis, value := range xyz {
				p.low[axis] = min(p.low[axis], value)
				p.high[axis] = max(p.high[axis], value)
				binary.LittleEndian.PutUint32(data[p.next+axis*4:], math.Float32bits(value))
			}
			if colors {
				copy(data[p.next+12:], rgba[:])
			}
			p.next += stride
		}
	}
	if len(parts) == 0 || (len(parts) == 1 && parts[0].low == parts[0].high) {
		return ErrCADEmptyResult
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	mode := 4
	if m.vertices == 2 {
		mode = 1
	}
	header, err := glbHeader(parts, format, stride, mode, size, m.originMM, m.features, m.bom)
	if err == nil && len(m.bom) > 0 && (28+len(header)+size > maxModelBytes || len(header) > 4<<20) {
		header, err = glbHeader(parts, format, stride, mode, size, m.originMM, m.features, nil)
	}
	if err == nil && len(m.features) > 0 && (28+len(header)+size > maxModelBytes || len(header) > 4<<20) {
		header, err = glbHeader(parts, format, stride, mode, size, m.originMM, nil, nil)
	}
	if err != nil {
		return err
	}
	return writeModelFile(path, header, data)
}

func linearByte(s byte) byte {
	c := float64(s) / 255
	if c <= 0.04045 {
		return byte(math.Round(c / 12.92 * 255))
	}
	return byte(math.Round(math.Pow((c+0.055)/1.055, 2.4) * 255))
}

func glbHeader(parts []*modelPart, format string, stride, mode, size int, origin [3]float64, features, bom json.RawMessage) ([]byte, error) {
	type obj = map[string]any
	var nodes, meshes, views, accessors []obj
	var roots []int
	materials := []obj{{"doubleSided": true, "pbrMetallicRoughness": obj{"metallicFactor": 0.35, "roughnessFactor": 0.46}}}
	for i, p := range parts {
		roots = append(roots, i)
		name, material := fmt.Sprintf("Body %d", p.id), 0
		if format == "cad-diff" {
			if p.id < 1 || p.id > 3 {
				return nil, ErrCADEmptyResult
			}
			name = [...]string{"", "common", "added", "removed"}[p.id]
			if p.id == 1 && len(parts) > 1 {
				material = len(materials)
				materials = append(materials, obj{"doubleSided": true, "alphaMode": "BLEND", "pbrMetallicRoughness": obj{"baseColorFactor": []float64{1, 1, 1, 0.32}, "metallicFactor": 0, "roughnessFactor": 0.8}})
			}
		}
		node := obj{"mesh": i, "name": name}
		if format == "cad-diff" {
			node["translation"] = [3]float64{origin[0] / 1000, origin[2] / 1000, -origin[1] / 1000}
		}
		nodes = append(nodes, node)
		views = append(views, obj{"buffer": 0, "byteOffset": p.start, "byteLength": p.count * stride, "byteStride": stride, "target": 34962})
		attributes := obj{"POSITION": len(accessors)}
		accessors = append(accessors, obj{"bufferView": i, "componentType": 5126, "count": p.count, "type": "VEC3", "min": p.low, "max": p.high})
		if stride == 16 {
			attributes["COLOR_0"] = len(accessors)
			accessors = append(accessors, obj{"bufferView": i, "byteOffset": 12, "componentType": 5121, "normalized": true, "count": p.count, "type": "VEC4"})
		}
		meshes = append(meshes, obj{"primitives": []obj{{"attributes": attributes, "mode": mode, "material": material}}})
	}
	extras := obj{"source": format, "stlAssumeMM": format == "stl"}
	if len(bom) > 0 && len(bom) <= 256<<10 {
		extras["bom"] = bom
	}
	if len(features) > 0 && len(features) <= 256<<10 {
		extras["features"] = features
		extras["mesh_origin_mm"] = origin
	}
	raw, err := json.Marshal(obj{
		"asset": obj{"version": "2.0", "generator": "OctoConv", "extras": extras},
		"scene": 0, "scenes": []obj{{"nodes": roots}}, "nodes": nodes, "meshes": meshes,
		"materials": materials,
		"buffers":   []obj{{"byteLength": size}}, "bufferViews": views, "accessors": accessors,
	})
	for len(raw)%4 != 0 {
		raw = append(raw, ' ')
	}
	return raw, err
}
