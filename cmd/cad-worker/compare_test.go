package main

import (
	"os"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

func TestCompareFailureCode(t *testing.T) {
	t.Parallel()
	code := cadEngineCode(convert.ErrCADCompareSolid)
	if protocolFailureCode(compareOperation, code) != "cad_unreadable" || protocolFailureCode(convert.OperationConvert, code) != "engine_error" || protocolFailureCode(compareOperation, "unknown") != "engine_error" {
		t.Fatal("incorrect failure classification")
	}
}

func TestCompareAssignment(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../schema/manifest-cad-diff.json")
	if err != nil {
		t.Fatal(err)
	}
	op, err := manifestOperation(raw)
	if err != nil || op != compareOperation {
		t.Fatalf("manifest: %s %v", op, err)
	}
	a := assignmentJSON{CapabilityID: compareCapability, CapabilityVersion: 1, Inputs: []fileLinkJSON{
		{Role: "source", Format: "step", Href: "https://files/a"},
		{Role: "source", Ordinal: 1, Format: "step", Href: "https://files/b"},
	}, Outputs: []fileLinkJSON{
		{Role: "primary", Format: "glb", Href: "https://files/model"},
		{Role: "report", Ordinal: 1, Format: "json", Href: "https://files/report"},
		{Role: "preview", Ordinal: 2, Format: "png", Href: "https://files/preview"},
	}}
	if _, ok := a.validatedOutputs(op); !ok {
		t.Fatal("valid pair")
	}
	if _, ok := a.validatedOutputs("convert"); ok {
		t.Fatal("converter accepted comparison")
	}
	a.Inputs[1].Ordinal = 0
	if _, ok := a.validatedOutputs(op); ok {
		t.Fatal("duplicate ordinal")
	}
	a.Inputs[1].Ordinal = 1
	a.Outputs = a.Outputs[:2]
	if _, ok := a.validatedOutputs(op); ok {
		t.Fatal("missing preview")
	}
	for _, bad := range []string{`{"align":null}`, `{"align":1}`, `null`, `{"align":true,"align":false}`, `{"scale":2}`} {
		if _, err := compareOptions([]byte(bad)); err == nil {
			t.Error(bad)
		}
	}
	opts, err := compareOptions([]byte(`{"align":true}`))
	if err != nil || opts["align"] != true {
		t.Fatal(opts, err)
	}
}
