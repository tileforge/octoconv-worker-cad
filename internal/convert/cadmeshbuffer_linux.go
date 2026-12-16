package convert

import (
	"os"

	"golang.org/x/sys/unix"
)

func newRenderMesh(_ string) (*os.File, error) {
	fd, err := unix.MemfdCreate("cad-triangles", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "cad-triangles"), nil
}

// Freeze the geometry before checking it and handing it to VTK.
func sealRenderMesh(mesh *os.File) error {
	const seals = unix.F_SEAL_WRITE | unix.F_SEAL_GROW | unix.F_SEAL_SHRINK | unix.F_SEAL_SEAL
	_, err := unix.FcntlInt(mesh.Fd(), unix.F_ADD_SEALS, seals)
	return err
}
