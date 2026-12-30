package convert

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestGLBGroupsBodiesAndConvertsCoordinates(t *testing.T) {
	m := modelMesh{vertices: 3, xyz: make([]byte, 108), bodies: make([]byte, 12), styles: []byte{255, 0, 0, 1, 0, 0, 0, 0, 0, 255, 0, 1}}
	for i, id := range []uint32{700, 1, 700} {
		binary.LittleEndian.PutUint32(m.bodies[4*i:], id)
		for j, x := range []float32{0, 0, 0, 1000, 0, 0, 0, 1000, 1000} {
			binary.LittleEndian.PutUint32(m.xyz[36*i+j*4:], math.Float32bits(x))
		}
	}
	out := filepath.Join(t.TempDir(), "sample.glb")
	if err := m.writeGLB(t.Context(), out, "step"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	u := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
	if string(b[:4]) != "glTF" || u(4) != 2 || int(u(8)) != len(b) || string(b[16:20]) != "JSON" {
		t.Fatal("invalid GLB header")
	}
	end := 20 + int(u(12))
	var doc struct {
		Nodes     []struct{ Name string }
		Accessors []struct{ Count int }
	}
	if err := json.Unmarshal(b[20:end], &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Nodes) != 2 || doc.Nodes[0].Name != "Body 700" || len(doc.Accessors) != 4 || doc.Accessors[0].Count != 6 || doc.Accessors[2].Count != 3 {
		t.Fatal("incorrect body ranges")
	}
	start := end + 8
	if string(b[end+4:start]) != "BIN\x00" || int(u(end)) != len(b)-start || b[start+12] != 255 || b[start+61] != 255 ||
		math.Float32frombits(u(start+36)) != 1 || math.Float32frombits(u(start+40)) != -1 {
		t.Fatal("bad colors, metre scale or Y-up rotation")
	}
}

func TestGLBRefusesMalformedGeometry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.glb")
	m := modelMesh{vertices: 3, xyz: make([]byte, 36)}
	binary.LittleEndian.PutUint32(m.xyz, math.Float32bits(float32(math.NaN())))
	if err := m.writeGLB(t.Context(), path, "stl"); !errors.Is(err, ErrCADEmptyResult) {
		t.Fatalf("non-finite coordinates: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left invalid file")
	}
	f, err := newRenderMesh(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := readModelMesh(t.Context(), f, cadVerdict{Triangles: 1}, "step"); !errors.Is(err, ErrCADEmptyResult) {
		t.Fatal("accepted truncated body data")
	}
}

func TestComparisonUsesSharedWorldTranslation(t *testing.T) {
	t.Parallel()
	raw, err := glbHeader([]*modelPart{{id: 1, count: 3}, {id: 3, count: 3}}, "cad-diff", 16, 4, 96, [3]float64{100000000.5, 2000, -3000}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Nodes []struct {
			Name        string
			Translation [3]float64
		}
		Materials []struct{ AlphaMode string }
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Nodes) != 2 || doc.Nodes[0].Name != "common" || doc.Nodes[1].Name != "removed" || len(doc.Materials) != 2 || doc.Materials[1].AlphaMode != "BLEND" {
		t.Fatal("layer metadata")
	}
	for _, n := range doc.Nodes {
		if n.Translation != [3]float64{100000.0005, -3, -2} {
			t.Fatal(n.Translation)
		}
	}
}

func TestGLBHoleMetadata(t *testing.T) {
	t.Parallel()
	parts := []*modelPart{{id: 1, count: 3}}
	for _, format := range []string{"step", "cad-diff", "iges", "stl"} {
		var features, bom json.RawMessage
		if format == "step" || format == "cad-diff" {
			bom = json.RawMessage(`{"version":1,"status":"ok","current":{}}`)
			features = json.RawMessage(`{"version":1,"status":"ok","holes":[]}`)
		}
		raw, err := glbHeader(parts, format, 16, 4, 48, [3]float64{1, 2, 3}, features, bom)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Asset struct {
				Extras struct {
					BOM      json.RawMessage `json:"bom"`
					Features json.RawMessage `json:"features"`
					Origin   *[3]float64     `json:"mesh_origin_mm"`
				}
			}
		}
		if err = json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		e := doc.Asset.Extras
		if string(e.BOM) != string(bom) || string(e.Features) != string(features) || (features != nil) != (e.Origin != nil) {
			t.Errorf("metadata mismatch for %s", format)
		}
	}
}
