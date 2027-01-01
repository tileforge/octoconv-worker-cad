package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

func fingerprintAssignment(base string) assignmentJSON {
	return assignmentJSON{CapabilityID: fingerprintCapability, CapabilityVersion: 1,
		Inputs:  []fileLinkJSON{{Role: "source", Format: "step", Href: base + "/input"}},
		Outputs: []fileLinkJSON{{Role: "primary", Format: "json", Href: base + "/output"}}}
}

func TestFingerprintAssignment(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../schema/manifest-cad-fingerprint.json")
	if err != nil {
		t.Fatal(err)
	}
	operation, err := manifestOperation(raw)
	if err != nil || operation != fingerprintOperation {
		t.Fatal(operation, err)
	}
	if _, err := manifestOperation([]byte(strings.Replace(string(raw), "json", "png", 1))); err == nil {
		t.Fatal("accepted altered manifest")
	}
	a := fingerprintAssignment("https://files")
	if _, ok := a.validatedOutputs(operation); !ok {
		t.Fatal("rejected fingerprint")
	}
	if _, ok := a.validatedOutputs("convert"); ok {
		t.Fatal("converter accepted fingerprint")
	}
	for _, bad := range []func(*assignmentJSON){
		func(a *assignmentJSON) { a.CapabilityVersion = 2 },
		func(a *assignmentJSON) { a.CapabilityID = repairCapability },
		func(a *assignmentJSON) { a.Inputs[0].Format = "iges" },
		func(a *assignmentJSON) { a.Inputs = append(a.Inputs, a.Inputs[0]) },
		func(a *assignmentJSON) { a.Outputs = append(a.Outputs, a.Outputs[0]) },
		func(a *assignmentJSON) { a.Outputs[0].Format = "png" },
		func(a *assignmentJSON) { a.Outputs[0].Role = "report" },
	} {
		wrong := fingerprintAssignment("https://files")
		bad(&wrong)
		if _, ok := wrong.validatedOutputs(operation); ok {
			t.Fatal("accepted invalid assignment", wrong)
		}
	}
	for _, param := range []string{"", "{}", "{ }", "null", "[]", `{"flags":"test"}`} {
		a.Parameters = []byte(param)
		_, err := a.renderOptions(operation, "step", "json")
		if (err == nil) != (param == "" || param == "{}" || param == "{ }") {
			t.Fatal(param, err)
		}
	}
}

func TestFingerprintCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := protocolClient{diff: &convert.CADConverter{}}
	if out, err := c.fingerprint(ctx, []byte("input"), 0); out != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("unexpected result", out, err)
	}
}

func TestFingerprintPayload(t *testing.T) {
	t.Parallel()
	const sample = `{"schema_version":1,"volume_mm3":100,"area_mm2":42,"moments_mm2":[1,2,3],"solids":1,"holes":[]}`
	if _, err := parseFingerprint([]byte(sample)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{sample + strings.Repeat(" ", maxFingerprintOutput),
		strings.Replace(sample, "100", "1e309", 1), strings.Replace(sample, "1,2,3", "1,3,2", 1),
		strings.Replace(sample, "[]", "null", 1), strings.Replace(sample, "[]", `[{"diameter_mm":3,"depth_mm":4}]`, 1),
		strings.Replace(sample, "[]", `[],"path":"filename"`, 1)} {
		if _, err := parseFingerprint([]byte(raw)); err == nil {
			t.Fatal("accepted invalid worker output")
		}
	}
}

func TestFingerprintFailureCodes(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"cad_unreadable", "cad_too_complex", "input_too_large", "cad_empty_result"} {
		if got := protocolFailureCode(fingerprintOperation, code); got != code {
			t.Errorf("code %s became %s", code, got)
		}
	}
	if got := protocolFailureCode(fingerprintOperation, "private_detail"); got != "engine_error" {
		t.Errorf("unexpected diagnostic %s", got)
	}
}
