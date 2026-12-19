package convert

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSTEPPreviewReuseKeys(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.step"), filepath.Join(dir, "b.stp")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("first"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var cache STEPPreviewCache
	t.Cleanup(cache.Clear)
	scope := strings.Repeat("a", 64)
	renderer := CADRenderConverter{}.WithSTEPPreviewCache(&cache, scope)
	for _, bad := range []string{"", strings.ToUpper(scope), strings.Repeat("z", 64), scope[1:]} {
		if renderer.WithSTEPPreviewCache(&cache, bad).reuse != nil {
			t.Fatal("accepted untrusted scope")
		}
	}
	opts := CADOpts{BodySurfaces: []CADBodySurface{{Body: 1, Material: "steel"}, {Body: 2, Material: "copper"}}}.Resolved()
	r := renderer.reuse.lookup("step", a, opts, true)
	if r == nil || r.hit != nil {
		t.Fatal("first render should miss")
	}
	entry := &stepGeometry{key: r.key}
	cache.store(entry, time.Minute)
	changed := opts
	changed.Material, changed.View, changed.Finish, changed.Color, changed.RenderMode = "aluminum", "front", "anodized", "blue", "realistic"
	changed.Size, changed.Dimensions = new(256), new(false)
	changed.BodySurfaces = []CADBodySurface{{Body: 1, Material: "copper"}, {Body: 2, Material: "steel"}}
	if got := renderer.reuse.lookup("step", b, changed, true); got == nil || got.hit != entry {
		t.Fatal("render-only change missed")
	}
	miss := func(r *stepReuse) {
		t.Helper()
		if r != nil && r.hit != nil {
			t.Fatal("incompatible geometry was reused")
		}
	}
	miss(renderer.reuse.lookup("iges", a, opts, true))
	miss(renderer.reuse.lookup("step", a, opts, false))
	miss(renderer.WithSTEPPreviewCache(&cache, strings.Repeat("b", 64)).reuse.lookup("step", a, opts, true))
	for _, change := range []func(*CADOpts){
		func(o *CADOpts) { o.Quality = "fine" },
		func(o *CADOpts) { o.Color = CADColorSource },
		func(o *CADOpts) { o.BodySurfaces = nil },
		func(o *CADOpts) { o.BodySurfaces = []CADBodySurface{{Body: 2}, {Body: 1}} },
		func(o *CADOpts) { o.BodySurfaces = []CADBodySurface{{Body: 1, Color: CADColorSource}, {Body: 2}} },
	} {
		altered := opts
		change(&altered)
		miss(renderer.reuse.lookup("step", a, altered, true))
	}
	if err := os.WriteFile(a, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	miss(renderer.reuse.lookup("step", a, opts, true))
	cache.Clear()
	miss(renderer.reuse.lookup("step", b, opts, true))
}

func TestSTEPPreviewCacheRestoresFreshBuffers(t *testing.T) {
	dir := t.TempDir()
	mesh, err := newRenderMesh(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mesh.Close()
	raw := make([]byte, 36)
	binary.LittleEndian.PutUint32(raw, math.Float32bits(3))
	if _, err = mesh.Write(raw); err != nil {
		t.Fatal(err)
	}
	bounds, err := validateRenderMesh(mesh, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	draft := cadMeasureDraft{Format: "step", Triangles: 1}
	var cache STEPPreviewCache
	t.Cleanup(cache.Clear)
	req := &stepReuse{cache: &cache}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req.save(ctx, mesh, draft, cadVerdict{})
	if cache.current != nil {
		t.Fatal("canceled render populated cache")
	}
	req.save(t.Context(), mesh, draft, cadVerdict{})
	cache.mu.Lock()
	entry := cache.current
	cache.mu.Unlock()
	if entry == nil {
		t.Fatal("missing cached geometry")
	}
	for range 2 {
		out, err := newRenderMesh(dir)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "fresh.json")
		if _, err := entry.restore(ctx, out, path); !errors.Is(err, context.Canceled) {
			t.Fatal("ignored cancellation")
		}
		v, err := entry.restore(t.Context(), out, path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := validateRenderMesh(out, v.Triangles, false)
		if err != nil || got != bounds {
			t.Fatalf("restored geometry: %v %v", got, err)
		}
		out.Close()
		parsed, err := parseCADMeasureDraft(path)
		if err != nil || parsed.Triangles != 1 || parsed.Format != "step" {
			t.Fatalf("unexpected draft: %v %v", parsed, err)
		}
	}
	cache.Clear()
	large, err := newRenderMesh(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer large.Close()
	if err := large.Truncate(stepCacheBytes + 1); err != nil {
		t.Fatal(err)
	}
	req.save(t.Context(), large, draft, cadVerdict{})
	if cache.current != nil {
		t.Fatal("oversized geometry cached")
	}
}

func TestSTEPPreviewCacheExpiryAndReplacement(t *testing.T) {
	var cache STEPPreviewCache
	t.Cleanup(cache.Clear)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cache.store(&stepGeometry{}, time.Millisecond)
		}()
	}
	wg.Wait()
	last := &stepGeometry{}
	cache.store(last, time.Minute)
	time.Sleep(10 * time.Millisecond)
	cache.mu.Lock()
	same := cache.current == last
	cache.mu.Unlock()
	if !same {
		t.Fatal("old timer evicted replacement")
	}
	cache.store(&stepGeometry{}, time.Millisecond)
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		cache.mu.Lock()
		empty := cache.current == nil && cache.expiry == nil
		cache.mu.Unlock()
		if empty {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("cache did not expire while idle")
}

func TestSTEPPreviewCacheRechecksFallbackBodies(t *testing.T) {
	dir := t.TempDir()
	source, err := newRenderMesh(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	zero, x, y, z := [3]float32{}, [3]float32{1, 0, 0}, [3]float32{0, 1, 0}, [3]float32{0, 0, 1}
	faces := [][3][3]float32{{zero, y, x}, {zero, x, z}, {zero, z, y}, {x, y, z}}
	if err := binary.Write(source, binary.LittleEndian, faces); err != nil {
		t.Fatal(err)
	}
	if _, err := validateRenderMesh(source, 4, false); err != nil {
		t.Fatal(err)
	}
	ref := stepTestReference()
	body := ref.Bodies[0]
	body.Triangles = 4
	draft := ref.Draft
	draft.Triangles = 4
	var cache STEPPreviewCache
	t.Cleanup(cache.Clear)
	req := &stepReuse{cache: &cache}
	req.save(t.Context(), source, draft, cadVerdict{retryReference: ref, StepBodies: []cadStepBody{body}, Triangles: 4})
	cache.mu.Lock()
	entry := cache.current
	cache.mu.Unlock()
	if entry == nil {
		t.Fatal("valid fallback was not retained")
	}
	for _, wrong := range []bool{true, false} {
		f, err := newRenderMesh(dir)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "out.json")
		v, err := entry.restore(t.Context(), f, path)
		if err != nil || v.retryReference == nil {
			t.Fatalf("missing OCCT reference: %v", err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("draft published before verification")
		}
		bounds, err := validateRenderMesh(f, v.Triangles, false)
		if err != nil {
			t.Fatal(err)
		}
		if wrong {
			v.StepBodies[0].Volume *= 2
		}
		err = v.saveStepDraft(t.Context(), f, bounds, path)
		f.Close()
		if wrong {
			if !errors.Is(err, ErrCADUnreadable) {
				t.Fatal("accepted incorrect body volume")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("published rejected measurements")
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
}
