package convert

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIGESCoverageUsesOnlyTheSealedTrianglePlane(t *testing.T) {
	mesh, err := newRenderMesh(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mesh.Close()
	// A YZ plate is best viewed from the side. Its location must not
	// influence the projected area, even when the style plane is present.
	if err := binary.Write(mesh, binary.LittleEndian, []float32{91, 0, 0, 91, 8, 0, 91, 0, 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := mesh.Write([]byte{255, 255, 255, 255}); err != nil {
		t.Fatal(err)
	}
	bounds, err := validateRenderMesh(mesh, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ previous, want string }{{"iso", "left"}, {"front", "left"}, {"left", ""}, {"right", ""}} {
		got, err := igesCoverageView(t.Context(), mesh, 1, bounds, tc.previous)
		if err != nil || got != tc.want {
			t.Errorf("after %s got %q, %v", tc.previous, got, err)
		}
	}
	if _, err := igesCoverageView(t.Context(), mesh, 2, bounds, "iso"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short read: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := igesCoverageView(ctx, mesh, 1, bounds, "iso"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestIGESViewRetryRequiresCoverageFailureAndUnpinnedView(t *testing.T) {
	for _, tc := range []struct {
		format, view string
		cause        error
		want         bool
	}{
		{"iges", "", errCADViewCoverage, true},
		{"iges", "auto", errCADViewCoverage, true},
		{"iges", "iso", errCADViewCoverage, false},
		{"iges", "top", errCADViewCoverage, false},
		{"iges", "", nil, false},
		{"iges", "", ErrCADRenderRejected, false},
		{"iges", "", ErrCADRenderTimeout, false},
		{"step", "", errCADViewCoverage, false},
		{"stl", "auto", errCADViewCoverage, false},
	} {
		if got := retryIGESView(tc.format, tc.view, tc.cause, CADPixelFacts{}, CADBackgroundOpq); got != tc.want {
			t.Errorf("%+v got %t", tc, got)
		}
	}
	if retryIGESView("iges", "", errCADViewCoverage, CADPixelFacts{Frac: 0.97}, CADBackgroundOpq) {
		t.Fatal("overfilled frame must not be retried")
	}
	if retryIGESView("iges", "", errCADViewCoverage, CADPixelFacts{}, CADBackgroundTr) {
		t.Fatal("missing alpha must not be retried")
	}
}

func TestIGESViewDeadlineKeepsRenderTimeout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "cad-render"), []byte("#!/bin/sh\nexec /bin/sleep 15\n"), 0700); err != nil {
		t.Fatal(err)
	}
	mesh, err := newRenderMesh(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mesh.Close()
	if err := binary.Write(mesh, binary.LittleEndian, []float32{0, 0, 0, 0, 8, 0, 0, 0, 10}); err != nil {
		t.Fatal(err)
	}
	box, err := validateRenderMesh(mesh, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		delay  time.Duration
		cancel bool
		want   error
	}{
		{100 * time.Millisecond, false, ErrCADRenderTimeout},
		{-time.Second, false, ErrCADRenderTimeout},
		{time.Second, true, context.Canceled},
	} {
		dst := filepath.Join(dir, "view.png")
		if err := os.WriteFile(dst, []byte("first"), 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		if tc.cancel {
			cancel()
		}
		_, _, err := (CADRenderConverter{}).recoverIGESView(ctx, time.Now().Add(tc.delay), cadRenderSource{mesh: mesh}, 1, box, dir, dst, CADOpts{}.Resolved(), "iso", errCADViewCoverage)
		cancel()
		if !errors.Is(err, tc.want) {
			t.Errorf("got %v, want %v", err, tc.want)
		}
	}
}
