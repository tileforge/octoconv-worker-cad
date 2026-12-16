// Command cadbench runs one isolated model render for the corpus benchmark.
package main

import (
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
	if len(os.Args) != 4 {
		return fmt.Errorf("usage: cadbench INPUT OUTPUT.png OPTIONS_JSON")
	}
	helper, err := sandbox.ResolveHelper("CAD_SANDBOX_DISABLED")
	if err != nil {
		return err
	}
	var opts map[string]any
	if err := json.Unmarshal([]byte(os.Args[3]), &opts); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	worker := convert.CADRenderConverter{CADConverter: convert.CADConverter{}.WithSandbox(helper)}
	return worker.Convert(ctx, os.Args[1], os.Args[2], opts)
}
