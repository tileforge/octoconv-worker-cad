package main

import (
	"os"
	"testing"
)

func TestRepairAssignment(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../schema/manifest-cad-repair.json")
	if err != nil {
		t.Fatal(err)
	}
	operation, err := manifestOperation(raw)
	if err != nil || operation != repairOperation {
		t.Fatal(operation, err)
	}
	a := assignmentJSON{CapabilityID: repairCapability, CapabilityVersion: 1, Inputs: []fileLinkJSON{{Role: "source", Format: "stl", Href: "https://files/in"}},
		Outputs: []fileLinkJSON{{Role: "primary", Format: "stl", Href: "https://files/out"}, {Role: "report", Ordinal: 1, Format: "json", Href: "https://files/report"}}}
	if _, ok := a.validatedOutputs(operation); !ok {
		t.Fatal("rejected repair")
	}
	if _, ok := a.validatedOutputs("convert"); ok {
		t.Fatal("converter accepted repair")
	}
	a.Inputs[0].Format = "step"
	if _, ok := a.validatedOutputs(operation); ok {
		t.Fatal("accepted STEP")
	}
	a.Inputs[0].Format = "stl"
	a.Outputs = a.Outputs[:1]
	if _, ok := a.validatedOutputs(operation); ok {
		t.Fatal("missing report")
	}
}

func TestRepairOptions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, raw   string
		valid, fill bool
	}{
		{"omitted", "", true, false}, {"defaults", "{}", true, false}, {"explicit", `{"fill_holes":true}`, true, true},
		{"null", `{"fill_holes":null}`, false, false}, {"string", `{"fill_holes":"true"}`, false, false},
		{"duplicate", `{"fill_holes":false,"fill_holes":true}`, false, false}, {"unknown", `{"align":true}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := repairOptions([]byte(tc.raw))
			if (err == nil) != tc.valid || (opts["fill_holes"] == true) != tc.fill {
				t.Fatal(opts, err)
			}
		})
	}
}
