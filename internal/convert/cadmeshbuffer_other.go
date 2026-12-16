//go:build !linux

package convert

import "os"

// Local development on Unix systems without Linux memfd support.
func newRenderMesh(dir string) (*os.File, error) {
	f, err := os.CreateTemp(dir, ".cad-triangles-")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func sealRenderMesh(*os.File) error { return nil }
