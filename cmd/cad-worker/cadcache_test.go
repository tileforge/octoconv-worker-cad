package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCADCacheScopeComesFromAssignmentOnly(t *testing.T) {
	const render = "octoconv.render.cad"
	scope := strings.Repeat("a", 64)
	raw, err := json.Marshal(scope)
	if err != nil {
		t.Fatal(err)
	}
	a := assignmentJSON{CapabilityID: render, CapabilityVersion: 3, Extensions: map[string]json.RawMessage{"cad_step_cache_scope": raw}}
	if a.stepCacheScope() != scope {
		t.Fatal("lost authenticated scope")
	}
	a.CapabilityVersion = 2
	if a.stepCacheScope() != "" {
		t.Fatal("old manifest accepted cache scope")
	}
	a.CapabilityVersion = 3
	a.CapabilityID = "octoconv.convert.cad"
	if a.stepCacheScope() != "" {
		t.Fatal("non-render accepted cache scope")
	}
	a.CapabilityID = render
	a.Extensions["cad_step_cache_scope"] = json.RawMessage("1")
	if a.stepCacheScope() != "" {
		t.Fatal("malformed scope accepted")
	}
	a.Extensions = nil
	a.Parameters = json.RawMessage(`{"cad_step_cache_scope":"` + scope + `"}`)
	if a.stepCacheScope() != "" {
		t.Fatal("render parameters provided scope")
	}
}
