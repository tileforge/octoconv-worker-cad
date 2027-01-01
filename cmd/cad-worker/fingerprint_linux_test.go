//go:build cadintegration

package main

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

// Run in the Linux model image with the cad-worker binary providing Landlock.
func TestFingerprintLinuxWorker(t *testing.T) {
	src, err := os.ReadFile("../../internal/convert/testdata/cad/synthetic/units_inch.step")
	if err != nil {
		t.Fatal(err)
	}
	uploaded := make(chan []byte, 1)
	completed := make(chan completeJSON, 1)
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/input":
			_, _ = w.Write(src)
		case r.Method == "PUT" && r.URL.Path == "/output":
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("wrong content type")
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			uploaded <- body
		case strings.HasSuffix(r.URL.Path, "/complete"):
			var complete completeJSON
			if err := json.NewDecoder(r.Body).Decode(&complete); err != nil {
				t.Error(err)
			}
			completed <- complete
		default:
			body, _ := io.ReadAll(r.Body)
			t.Errorf("unexpected %s: %s", r.URL.Path, body)
		}
	}), nil)
	conv := convert.CADConverter{}.WithSandbox([]string{"/usr/local/bin/cad-worker", sandbox.ExecMode})
	c.diff, c.fileHTTP, c.operation, c.engineLimit = &conv, c.coreHTTP, fingerprintOperation, time.Minute
	a := fingerprintAssignment(c.core.String())
	a.AttemptID, a.AttemptToken = "a", "token"
	a.AttemptDeadline = time.Now().Add(time.Minute).Format(time.RFC3339Nano)
	a.LeaseExpiresAt = a.AttemptDeadline
	a.Limits.MaxOutputBytes = maxFingerprintOutput
	if err := c.runAssignment(t.Context(), a, controlJSON{}); err != nil {
		t.Fatal(err)
	}
	if len(uploaded) != 1 || len(completed) != 1 {
		t.Fatal("missing upload or completion")
	}
	doc, err := parseFingerprint(<-uploaded)
	if err != nil || math.Abs(doc.VolumeMM3-6*25.4*25.4*25.4) > 1e-5 || doc.Solids != 1 {
		t.Fatalf("inch STEP was not normalized to mm: %+v %v", doc, err)
	}
	if arts := (<-completed).Artifacts; len(arts) != 1 || arts[0].Role != "primary" || arts[0].Format != "json" {
		t.Fatal(arts)
	}
}
