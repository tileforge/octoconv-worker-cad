package convert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIGESDraftAfterTimeoutHasFreshDescriptor(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
if [ "$4" = standard ]; then
    printf stale >&3
    exec /bin/sleep 15
fi
[ "$4" = draft ] || exit 64
printf ok >&3
echo 'CADVERDICT {"stage":"mesh","verdict":"ok","triangles":1}'
`
	if err := os.WriteFile(filepath.Join(dir, "cad-mesh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := CADConverter{MeshTimeout: time.Second * 2}
	opts := CADOpts{}.Resolved()
	mesh, _, err := c.igesPreview(t.Context(), dir, "part.iges", opts, filepath.Join(dir, "draft"), 200*time.Millisecond, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer mesh.Close()
	var data [2]byte
	if _, err := mesh.ReadAt(data[:], 0); err != nil || string(data[:]) != "ok" {
		t.Fatalf("partial output leaked: %q %v", data, err)
	}
}

func TestIGESDoesNotRetryInvalidInput(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
[ "$4" = standard ] || exit 64
echo 'CADVERDICT {"stage":"mesh","verdict":"incomplete","reason":"mesh_status"}'
exit 2
`
	if err := os.WriteFile(filepath.Join(dir, "cad-mesh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := CADConverter{}
	_, _, err := c.preparePreviewMesh(t.Context(), dir, "iges", "bad.iges", CADOpts{}.Resolved(), "draft", true)
	if !errors.Is(err, ErrCADUnreadable) {
		t.Fatalf("lost original failure: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = c.preparePreviewMesh(ctx, dir, "iges", "bad.iges", CADOpts{}.Resolved(), "draft", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
}

func TestIGESRetryRespectsShortBudgetAndPartialDraft(t *testing.T) {
	for _, tc := range []struct {
		name    string
		short   bool
		partial bool
	}{
		{"short", true, false}, {"draft exists", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			draft := filepath.Join(dir, "measure.json")
			script := `#!/bin/sh
[ "$4" = standard ] || exit 64
exec /bin/sleep 15
`
			if err := os.WriteFile(filepath.Join(dir, "cad-mesh"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			c := CADConverter{MeshTimeout: 2 * time.Second}
			if tc.short {
				c.MeshTimeout = 200 * time.Millisecond
			}
			if tc.partial {
				if err := os.WriteFile(draft, []byte("partial"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, _, err := c.igesPreview(t.Context(), dir, "part.iges", CADOpts{}.Resolved(), draft, 200*time.Millisecond, time.Second)
			if !errors.Is(err, ErrCADMeshTimeout) {
				t.Fatalf("unexpected retry or error: %v", err)
			}
		})
	}
}

func TestExplicitIGESQualityKeepsItsSingleAttempt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
[ "$4" = "$6" ] || exit 64
echo 'CADVERDICT {"stage":"mesh","verdict":"ok","triangles":1}'
`
	if err := os.WriteFile(filepath.Join(dir, "cad-mesh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"draft", "standard", "fine"} {
		mesh, _, err := (CADConverter{}).preparePreviewMesh(t.Context(), dir, "iges", "input", CADOpts{Quality: q}, q, false)
		if err != nil {
			t.Fatal(err)
		}
		mesh.Close()
	}
}
