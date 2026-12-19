package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

// Use the same stage-aware entry point as the real model and drawing helpers.
func (c optionsRenderConverter) ConvertWithStages(ctx context.Context, in, out string, opts map[string]any, sink convert.StageSink) error {
	if sink != nil {
		stages, _ := convert.CADStages(convert.OperationRender, filepath.Ext(in), "png")
		for i, s := range stages {
			sink.Stage(convert.StageUpdate{Stage: s, Index: i + 1, Count: len(stages)})
			if err := ctx.Err(); err != nil {
				return err
			}
		}
	}
	return c.Convert(ctx, in, out, opts)
}

type stageTestConverter struct{ convert.CADConverter }

func (stageTestConverter) ConvertWithStages(ctx context.Context, _, out string, _ map[string]any, sink convert.StageSink) error {
	for i, name := range []string{"guard", "mesh", "judge"} {
		sink.Stage(convert.StageUpdate{Stage: name, Index: i + 1, Count: 3})
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return os.WriteFile(out, []byte("stl"), 0600)
}

func useStageTestConverters(t *testing.T) {
	t.Helper()
	old := convert.Default
	convert.Default = convert.NewRegistry()
	t.Cleanup(func() { convert.Default = old })
	convert.Default.Register(stageTestConverter{})
	convert.Default.Register(optionsRenderConverter{})
}

func TestAssignmentReportsCADStages(t *testing.T) {
	useStageTestConverters(t)
	for _, tc := range []struct {
		op, from, to string
		want         []string
	}{
		{"render", "step", "png", []string{"guard", "mesh", "render", "judge"}},
		{"render", "stl", "png", []string{"mesh", "render", "judge"}},
		{"render", "dxf", "png", []string{"guard", "dxf", "ink", "rsvg", "judge"}},
		{"convert", "step", "stl", []string{"guard", "mesh", "judge"}},
	} {
		t.Run(tc.from+"-"+tc.to, func(t *testing.T) {
			frames := make(chan map[string]any, 10)
			completed := make(chan struct{}, 1)
			c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet:
					_, _ = w.Write([]byte("model"))
				case r.Method == http.MethodPut:
					w.WriteHeader(http.StatusNoContent)
				case strings.HasSuffix(r.URL.Path, "/progress"):
					var frame map[string]any
					if err := json.NewDecoder(r.Body).Decode(&frame); err != nil {
						t.Error(err)
					}
					frames <- frame
				case strings.HasSuffix(r.URL.Path, "/complete"):
					completed <- struct{}{}
				default:
					t.Errorf("unexpected call %s", r.URL.Path)
				}
			}), nil)
			c.fileHTTP, c.operation, c.engineLimit = c.coreHTTP, tc.op, time.Minute
			later := time.Now().Add(time.Minute).Format(time.RFC3339Nano)
			a := assignmentJSON{AttemptID: "attempt", AttemptToken: "token", AttemptDeadline: later, LeaseExpiresAt: later,
				Inputs:  []fileLinkJSON{{Role: "source", Format: tc.from, Href: c.core.String() + "/input"}},
				Outputs: []fileLinkJSON{{Role: "primary", Format: tc.to, Href: c.core.String() + "/output"}}}
			if err := c.runAssignment(t.Context(), a, controlJSON{}); err != nil {
				t.Fatal(err)
			}
			if len(completed) != 1 || len(frames) != len(tc.want) {
				t.Fatalf("got %d stages and %d completions", len(frames), len(completed))
			}
			for i, stage := range tc.want {
				got := <-frames
				want := map[string]any{"protocol_version": float64(protocolVersion), "percent": nil, "stage": stage, "stage_index": float64(i + 1), "stage_count": float64(len(tc.want))}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got %v, want %v", got, want)
				}
			}
		})
	}
}

func TestStageProgressRateLimit(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		ctx, stop := context.WithCancel(t.Context())
		calls := make(chan string, 3)
		c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			calls <- string(raw)
			if len(calls) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"code":"rate_limited"}`)
				if cancel {
					stop()
				}
				return
			}
			w.WriteHeader(http.StatusOK)
		}), nil)
		err := c.postStage(ctx, assignmentJSON{AttemptID: "attempt", AttemptToken: "token"}, convert.StageUpdate{Stage: "judge", Index: 5, Count: 5})
		stop()
		if cancel {
			if !errors.Is(err, context.Canceled) || len(calls) != 1 {
				t.Fatalf("canceled report: %v, calls=%d", err, len(calls))
			}
		} else if err != nil || len(calls) != 2 || (<-calls) != (<-calls) {
			t.Fatalf("rate-limited report: %v", err)
		}
	}
}
