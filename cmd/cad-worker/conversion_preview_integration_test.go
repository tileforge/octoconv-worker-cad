package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

type testCADPoster struct {
	convert.CADRenderConverter
	staged *atomic.Bool
	t      *testing.T
}

func (r testCADPoster) Convert(ctx context.Context, in, out string, opts map[string]any) error {
	if !r.staged.Load() {
		r.t.Error("preview started before the primary upload")
	}
	return (testPoster{}).Convert(ctx, in, out, opts)
}

func TestConversionPreviewAssignment(t *testing.T) {
	old := convert.Default
	convert.Default = convert.NewRegistry()
	t.Cleanup(func() { convert.Default = old })
	var staged atomic.Bool
	convert.Default.Register(stageTestConverter{})
	convert.Default.Register(testCADPoster{staged: &staged, t: t})
	uploaded := make(chan bool, 1)
	complete := make(chan completeJSON, 1)
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET":
			_, _ = w.Write([]byte("model"))
		case r.Method == "PUT" && r.URL.Path == "/output":
			staged.Store(true)
		case r.Method == "PUT" && r.URL.Path == "/poster":
			uploaded <- true
		case strings.HasSuffix(r.URL.Path, "/progress"):
		case strings.HasSuffix(r.URL.Path, "/complete"):
			var message completeJSON
			if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
				t.Error(err)
			}
			complete <- message
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}), nil)
	c.fileHTTP, c.operation, c.engineLimit = c.coreHTTP, convert.OperationConvert, time.Minute
	expiry := time.Now().Add(time.Minute).Format(time.RFC3339Nano)
	a := assignmentJSON{AttemptID: "a", AttemptToken: "token", AttemptDeadline: expiry, LeaseExpiresAt: expiry,
		Inputs:     []fileLinkJSON{{Role: "source", Format: "step", Href: c.core.String() + "/input"}},
		Outputs:    []fileLinkJSON{{Role: "primary", Format: "stl", Href: c.core.String() + "/output"}},
		Extensions: map[string]json.RawMessage{"preview": json.RawMessage(`{"enabled":true,"sizes":[128],"format":"webp","links":["` + c.core.String() + `/poster"]}`)}}
	if err := c.runAssignment(t.Context(), a, controlJSON{}); err != nil {
		t.Fatal(err)
	}
	if len(uploaded) != 1 || len(complete) != 1 {
		t.Fatal("missing preview PUT or completion")
	}
	result := <-complete
	receipts, ok := result.Extensions["previews"].([]any)
	if !ok || len(receipts) != 1 || receipts[0].(map[string]any)["ordinal"] != float64(1) {
		t.Fatal(result.Extensions)
	}
}
