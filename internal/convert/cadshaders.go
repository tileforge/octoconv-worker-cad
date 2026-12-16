package convert

import (
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Only the embedded preflight fixture supplies shader binaries. Never read a
// cache back from a real job, even when it rendered successfully.
type cadShaderSeed struct {
	driver string
	files  map[string][]byte
}

// The model image uses Mesa's single-file llvmpipe cache. Treat other
// layouts, partial writes and large caches as a cold start.
func readCADShaderSeed(dir string) *cadShaderSeed {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	paths, err := fs.Glob(root.FS(), "mesa_shader_cache_sf/*/llvmpipe")
	if err != nil || len(paths) != 1 {
		return nil
	}
	buildID := filepath.Base(filepath.Dir(paths[0]))
	if _, err := hex.DecodeString(buildID); err != nil || len(buildID) != 40 {
		return nil
	}
	seed := &cadShaderSeed{driver: paths[0], files: make(map[string][]byte)}
	const limit = 2 << 20
	for _, name := range []string{"foz_cache.foz", "foz_cache_idx.foz", "index"} {
		path := filepath.Join(seed.driver, name)
		info, err := root.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > limit {
			return nil
		}
		f, err := root.Open(path)
		if err != nil {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		f.Close()
		if err != nil || int64(len(data)) != info.Size() {
			return nil
		}
		seed.files[name] = data
	}
	return seed
}

// Mesa may append to the cache. Give each renderer a private copy under
// its existing Landlock grant. A failed copy must still allow a cold render.
func (seed *cadShaderSeed) install(jobDir string) string {
	dir, err := os.MkdirTemp(jobDir, ".cad-shaders-")
	if err != nil {
		return ""
	}
	driver := filepath.Join(dir, seed.driver)
	if os.MkdirAll(driver, 0o700) != nil {
		os.RemoveAll(dir)
		return ""
	}
	for name, data := range seed.files {
		if os.WriteFile(filepath.Join(driver, name), data, 0o600) != nil {
			os.RemoveAll(dir)
			return ""
		}
	}
	return dir
}
