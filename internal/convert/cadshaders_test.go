package convert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCADShaderSeedIsPrivateToEachRender(t *testing.T) {
	dir := t.TempDir()
	driver := filepath.Join("mesa_shader_cache_sf", strings.Repeat("a", 40), "llvmpipe")
	if err := os.MkdirAll(filepath.Join(dir, driver), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"foz_cache.foz", "foz_cache_idx.foz", "index", "unrelated"} {
		if err := os.WriteFile(filepath.Join(dir, driver, name), []byte("trusted"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seed := readCADShaderSeed(dir)
	if seed == nil {
		t.Fatal("missing shader seed")
	}
	for i := 0; i < 2; i++ {
		job := t.TempDir()
		cache := seed.install(job)
		if cache == "" || filepath.Dir(cache) != job {
			t.Fatal("shader cache outside job")
		}
		files, err := os.ReadDir(filepath.Join(cache, driver))
		if err != nil || len(files) != 3 {
			t.Fatalf("expected just the three Mesa files, got %v, %v", files, err)
		}
		for _, f := range files {
			path := filepath.Join(cache, driver, f.Name())
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "trusted" {
				t.Fatalf("job %d inherited %q, %v", i, data, err)
			}
			if err := os.WriteFile(path, []byte("job"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestCADShaderSeedRejectsUnsafeCache(t *testing.T) {
	dir := t.TempDir()
	if readCADShaderSeed(dir) != nil {
		t.Fatal("empty preflight should render cold")
	}
	driver := filepath.Join(dir, "mesa_shader_cache_sf", strings.Repeat("b", 40), "llvmpipe")
	if err := os.MkdirAll(driver, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(driver, "foz_cache_idx.foz"), []byte("idx"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(driver, "index"), []byte("index"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(driver, "foz_cache.foz")
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if readCADShaderSeed(dir) != nil {
		t.Fatal("followed a symlink outside the preflight")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, (2<<20)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if readCADShaderSeed(dir) != nil {
		t.Fatal("loaded oversized cache")
	}
}
