package convert

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/measurements"
)

func stepTestReference() *cadStepReference {
	box := measurements.BBox{Min: []float64{0, 0, 0}, Max: []float64{1, 1, 1}}
	area := 1.5 + math.Sqrt(3)/2
	return &cadStepReference{
		Draft: cadMeasureDraft{
			Format: "step", DeclaredUnit: "mm", AppliedFactor: floatPtr(1),
			BBox: box, Bodies: []cadMeasureBody{{BBox: box}},
			Solids: intPtr(1), ClosedSolids: intPtr(1), Volume: floatPtr(1. / 6), Area: floatPtr(area),
		},
		Bodies: []cadStepBody{{Volume: 1. / 6, Area: area}},
	}
}

func TestStepRetryEligibility(t *testing.T) {
	c := CADConverter{stepFallback: true}
	o := CADOpts{Quality: CADQualityStd}
	if !c.stepRetryAllowed("step", o) || (CADConverter{}).stepRetryAllowed("step", o) {
		t.Fatal("STEP retry must be opt-in")
	}
	for _, format := range []string{"stl", "iges"} {
		if c.stepRetryAllowed(format, o) {
			t.Fatal(format)
		}
	}
	for _, opts := range []CADOpts{
		{Quality: "draft"}, {Quality: "fine"}, {Quality: CADQualityStd, Color: CADColorSource},
		{Quality: CADQualityStd, BodySurfaces: []CADBodySurface{{Body: 0}}},
	} {
		if c.stepRetryAllowed("step", opts) {
			t.Fatalf("unsupported STEP options %+v", opts)
		}
	}
	for _, reason := range []string{"read_failed", "triangle_limit", "no_shape", "load_check_fail", "mesh_count_mismatch", "mesh_status", "face_not_triangulated"} {
		v := cadVerdict{Verdict: "incomplete", Reason: reason, StepReference: stepTestReference()}
		if v.canRetryStep() != (reason == "mesh_status" || reason == "face_not_triangulated") {
			t.Fatal(reason)
		}
		v.Verdict = "too_complex"
		if v.canRetryStep() {
			t.Fatal("retried complexity refusal")
		}
	}
}

func TestStepReferenceMustCoverTheAssembly(t *testing.T) {
	for name, change := range map[string]func(*cadStepReference){
		"invalid solid":   func(r *cadStepReference) { r.Draft.ClosedSolids = intPtr(0) },
		"missing body":    func(r *cadStepReference) { r.Draft.Bodies = nil },
		"missing mass":    func(r *cadStepReference) { r.Bodies = nil },
		"unknown units":   func(r *cadStepReference) { r.Draft.DeclaredUnit = "" },
		"scale":           func(r *cadStepReference) { r.Draft.AppliedFactor = floatPtr(25.4) },
		"incorrect total": func(r *cadStepReference) { r.Draft.Volume = floatPtr(0.5) },
		"invalid area":    func(r *cadStepReference) { r.Bodies[0].Area = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			r := stepTestReference()
			change(r)
			if r.complete() {
				t.Fatal("accepted incomplete reference")
			}
		})
	}
}

// Use a real descriptor, including the Linux seal, and deliberately disagree
// with the helper's mass report without changing the global bounding box.
func TestVerifyStepBufferAndPublishOCCTMeasurements(t *testing.T) {
	for _, name := range []string{"good", "wrong analytic volume", "wrong area", "wrong display volume", "missing triangles", "missing body", "wrong body placement"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			mesh, err := newRenderMesh(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer mesh.Close()
			r := stepTestReference()
			if !r.complete() {
				t.Fatal("incomplete fixture")
			}
			b := r.Bodies[0]
			b.Triangles = 4
			b.Volume *= 1.0001
			v := cadVerdict{Triangles: 4, StepBodies: []cadStepBody{b}, retryReference: r}
			zero, x, y, z := [3]float32{}, [3]float32{1, 0, 0}, [3]float32{0, 1, 0}, [3]float32{0, 0, 1}
			faces := [][3][3]float32{{zero, y, x}, {zero, x, z}, {zero, z, y}, {x, y, z}}
			switch name {
			case "wrong analytic volume":
				v.StepBodies[0].Volume *= 1.0763
			case "wrong area":
				v.StepBodies[0].Area *= 1.02
			case "wrong display volume":
				faces[3][2][2] = 0.8
			case "missing triangles":
				v.StepBodies[0].Triangles--
			case "missing body":
				v.StepBodies = nil
			case "wrong body placement":
				r.Draft.Bodies[0].BBox.Min = []float64{0.2, 0, 0}
			}
			if err := binary.Write(mesh, binary.LittleEndian, faces); err != nil {
				t.Fatal(err)
			}
			bounds, err := validateRenderMesh(mesh, 4, false)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, cadMeasureDraftName)
			err = v.saveStepDraft(t.Context(), mesh, bounds, path)
			if name != "good" {
				if !errors.Is(err, ErrCADUnreadable) {
					t.Fatalf("got %v", err)
				}
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("published an invalid draft")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			d, err := parseCADMeasureDraft(path)
			if err != nil || d.Volume == nil || *d.Volume != *r.Draft.Volume || d.Triangles != 4 || d.DeclaredUnit != "mm" {
				t.Fatalf("draft %+v, %v", d, err)
			}
		})
	}
}

func TestOnlyExplicitMeshFailureStartsStepRetry(t *testing.T) {
	for _, code := range []string{"2", "1", "4"} {
		t.Run(code, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			ref, err := json.Marshal(stepTestReference())
			if err != nil {
				t.Fatal(err)
			}
			primary := "#!/bin/sh\necho 'CADVERDICT {\"stage\":\"mesh\",\"verdict\":\"incomplete\",\"reason\":\"mesh_status\",\"step_reference\":" + string(ref) + "}'\nexit " + code + "\n"
			secondary := `#!/bin/sh
echo 'CADVERDICT {"stage":"mesh","verdict":"ok","triangles":4,"step_bodies":[{"triangles":4,"volume":0.16667,"area":2.366}]}'
`
			for name, script := range map[string]string{"cad-mesh": primary, "cad-step": secondary} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			mesh, err := newRenderMesh(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer mesh.Close()
			c := CADConverter{stepFallback: true}
			v, err := c.previewMeshStage(t.Context(), dir, "step", "input", CADOpts{Quality: CADQualityStd}, "draft", mesh)
			if code == "2" {
				if err != nil || v.retryReference == nil || v.Triangles != 4 {
					t.Fatalf("missing verified retry %+v, %v", v, err)
				}
			} else if !errors.Is(err, ErrCADUnreadable) || v.retryReference != nil {
				t.Fatalf("unexpected retry %+v, %v", v, err)
			}
		})
	}
}
