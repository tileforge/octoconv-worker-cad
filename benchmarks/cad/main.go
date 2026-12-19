// Command cadbench runs isolated CAD previews in a fresh or preflighted worker.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
	"github.com/tileforge/octoconv-worker-cad/internal/sandbox"
)

func main() {
	if sandbox.RunExecModeIfRequested(os.Args) {
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	batch := len(os.Args) == 2 && os.Args[1] == "--batch"
	if !batch && len(os.Args) != 4 {
		return fmt.Errorf("usage: cadbench --batch | INPUT OUTPUT.png OPTIONS_JSON")
	}
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil {
		return err
	}
	converter := convert.CADConverter{}.WithSandbox(helper)
	if batch {
		if len(helper) == 0 {
			return fmt.Errorf("batch benchmarks require the worker sandbox")
		}
		return runBatch(converter)
	}
	var opts map[string]any
	if err := json.Unmarshal([]byte(os.Args[3]), &opts); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	worker := convert.CADRenderConverter{CADConverter: converter}
	return worker.Convert(ctx, os.Args[1], os.Args[2], opts)
}

// Run preflight once, as a long-lived worker does. The Python harness stages
// a fresh job directory, samples RSS and verifies each output before the next
// line. Converter failures are data, while a broken transport stops the run.
func runBatch(converter convert.CADConverter) error {
	cache, err := convert.STEPPreviewCacheFromEnv()
	if err != nil {
		return err
	}
	defer cache.Clear()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := convert.CADPreflight(ctx, &converter); err != nil {
		return fmt.Errorf("preflight: %w", err)
	}
	worker := convert.CADRenderConverter{CADConverter: converter}
	out := json.NewEncoder(os.Stdout)
	if err := out.Encode(map[string]bool{"ready": true}); err != nil {
		return err
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var req struct {
			Input      string         `json:"input"`
			CacheScope string         `json:"cache_scope"`
			Output     string         `json:"output"`
			Options    map[string]any `json:"options"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), convert.CADDefaultEngineTimeout)
		timer := stageTimer{elapsed: make(map[string]int64)}
		start := time.Now()
		renderer := worker.WithSTEPPreviewCache(cache, req.CacheScope)
		err := renderer.ConvertWithStages(ctx, req.Input, req.Output, req.Options, &timer)
		end := time.Now()
		cancel()
		timer.finish(end)
		result := map[string]any{"wall_ms": float64(end.Sub(start).Microseconds()) / 1000, "stage_us": timer.elapsed}
		if err != nil {
			result["error"] = err.Error()
			result["failed_stage"] = timer.current
		}
		if err := out.Encode(result); err != nil {
			return err
		}
	}
	return scanner.Err()
}

type stageTimer struct {
	current string
	start   time.Time
	elapsed map[string]int64
}

func (s *stageTimer) Stage(u convert.StageUpdate) {
	now := time.Now()
	s.finish(now)
	s.current, s.start = u.Stage, now
}

func (s *stageTimer) finish(now time.Time) {
	if s.current != "" {
		s.elapsed[s.current] += now.Sub(s.start).Microseconds()
	}
}
