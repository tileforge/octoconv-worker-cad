package main

import (
	"os"
	"testing"
)

func TestDrawingAssignment(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../schema/manifest-cad-drawing.json")
	if err != nil {
		t.Fatal(err)
	}
	op, err := manifestOperation(raw)
	if err != nil || op != drawingOperation {
		t.Fatal(op, err)
	}
	a := assignmentJSON{CapabilityID: drawingCapability, CapabilityVersion: 1, Inputs: []fileLinkJSON{{Role: "source", Format: "step", Href: "https://files/in"}},
		Outputs: []fileLinkJSON{{Role: "primary", Format: "pdf", Href: "https://files/out"}, {Role: "report", Ordinal: 1, Format: "json", Href: "https://files/report"}}}
	if _, ok := a.validatedOutputs(op); !ok {
		t.Fatal("valid drawing")
	}
	a.Inputs[0].Format = "dxf"
	if _, ok := a.validatedOutputs(op); ok {
		t.Fatal("accepted drawing input")
	}
	a.Inputs[0].Format = "iges"
	a.Outputs = a.Outputs[:1]
	if _, ok := a.validatedOutputs(op); ok {
		t.Fatal("missing report")
	}
}
func TestDrawingOptions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, format, raw string
		valid             bool
	}{
		{"omitted", "stl", "", true}, {"inch", "stl", `{"assume_unit":"inch","hidden_lines":true}`, true},
		{"declared", "step", `{"assume_unit":"inch"}`, false}, {"null", "stl", `{"sheet":null}`, false},
		{"duplicate", "iges", `{"sheet":"a4","sheet":"a3"}`, false}, {"wrong type", "stl", `{"sheet":[]}`, false},
		{"invalid projection", "iges", `{"projection":"side"}`, false}, {"unknown", "step", `{"foo":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := drawingOptions(tc.format, []byte(tc.raw)); (err == nil) != tc.valid {
				t.Fatal(err)
			}
		})
	}
}
