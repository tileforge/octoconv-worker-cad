"""Geometry and image checks for automatic camera selection in the model image."""
from pathlib import Path
import runpy
import struct
import tempfile

import numpy as np
from vtkmodules.vtkIOGeometry import vtkSTLReader

helpers = Path(__file__).parent
render_with_verdict = runpy.run_path(str(helpers / "cad_render_surface_test.py"))["render_with_verdict"]
automatic_view = runpy.run_path(str(helpers / "cad-render"))["automatic_view"]


def box(x, y, z, center=(0, 0, 0)):
    corners = np.array([[i, j, k] for k in (-z, z) for j in (-y, y) for i in (-x, x)]) / 2 + center
    quads = [(0, 2, 3, 1), (4, 5, 7, 6), (0, 1, 5, 4), (2, 6, 7, 3), (0, 4, 6, 2), (1, 3, 7, 5)]
    return np.array([corners[list(tri)] for a, b, c, d in quads for tri in ((a, b, c), (a, c, d))])


def write(path, triangles):
    with path.open("wb") as stream:
        stream.write(bytes(80) + struct.pack("<I", len(triangles)))
        for tri in triangles:
            stream.write(struct.pack("<12fH", 0, 0, 0, *tri.flat, 0))


def main():
    with tempfile.TemporaryDirectory() as work:
        source, target = Path(work) / "part.stl", Path(work) / "frame.png"
        plate = box(100, 80, 2)
        for triangles, expected in [
            (plate, {"top"}),
            (plate[:, :, [2, 0, 1]], {"left"}),
            (plate[:, :, [0, 2, 1]], {"front"}),
            (box(50, 50, 50), {"iso"}),
            (box(100, 3, 3), {"front", "top", "iso"}),
            (np.concatenate([plate, box(32, 32, 9, (0, 0, -5.5))]), {"bottom"}),
        ]:
            for offset in (0, 100000):
                write(source, triangles + offset)
                reader = vtkSTLReader()
                reader.SetFileName(str(source))
                reader.Update()
                chosen = automatic_view(reader.GetOutput())
                assert chosen in expected, (chosen, expected, offset)
        for name, triangles, mode in [("top", plate, "technical"), ("iso", box(50, 50, 50), "realistic")]:
            write(source, triangles)
            opts = ["--view", "auto", "--background", "transparent", "--render-mode", mode]
            auto, info = render_with_verdict(source, target, *opts)
            opts[1] = name
            explicit, control = render_with_verdict(source, target, *opts)
            assert info["view"] == name and info["projection"] == control["projection"]
            assert np.array_equal(auto, explicit)
    print("ok")


if __name__ == "__main__":
    main()
