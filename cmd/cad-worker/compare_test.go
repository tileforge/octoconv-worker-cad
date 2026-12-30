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

func TestCompareDrawingAssignment(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../schema/manifest-caddraw-diff.json")
	if err != nil {
		t.Fatal(err)
	}
	op, err := manifestOperation(raw)
	if err != nil || op != compareOperation {
		t.Fatal(err)
	}
	a := assignmentJSON{CapabilityID: drawingCompareCapability, CapabilityVersion: 1, Inputs: []fileLinkJSON{
		{Role: "source", Format: "pdf", Href: "https://files/x"}, {Role: "source", Format: "pdf", Ordinal: 1, Href: "https://files/y"}},
		Outputs: []fileLinkJSON{{Role: "primary", Format: "png", Href: "https://files/diff"}, {Role: "report", Ordinal: 1, Format: "json", Href: "https://files/report"}, {Role: "preview", Ordinal: 2, Format: "png", Href: "https://files/pair"}}}
	if _, ok := a.validatedOutputs(op); !ok {
		t.Fatal("pdf")
	}
	a.Inputs[1].Format = "dxf"
	if _, ok := a.validatedOutputs(op); ok {
		t.Fatal("mixed revisions")
	}
	a.Inputs[0].Format = "dxf"
	if _, ok := a.validatedOutputs(op); !ok {
		t.Fatal("dxf")
	}
	a.CapabilityID = compareCapability
	if _, ok := a.validatedOutputs(op); ok {
		t.Fatal("wrong worker")
	}
	for _, invalid := range []string{`{"page":0}`, `{"revision_page":1001}`, `{"align":null}`, `{"page":1,"page":1}`, `{"page":1.5}`, `{"page":true}`} {
		if _, err := parseDiffOptions([]byte(invalid), true); err == nil {
			t.Error(invalid)
		}
	}
	raw = []byte(`{"page":2,"revision_page":1,"align":true}`)
	if opts, err := parseDiffOptions(raw, true); err != nil || opts["page"] != 2 || opts["revision_page"] != 1 || opts["align"] != true {
		t.Fatal(opts, err)
	}
	if _, err := parseDiffOptions(raw, false); err == nil {
		t.Fatal("page accepted for a model")
	}
}
