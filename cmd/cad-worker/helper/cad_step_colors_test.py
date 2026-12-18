"""Round-trip STEP colors through the same shared buffer used by the worker."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

import numpy as np
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.gp import gp_Pnt
from OCP.IFSelect import IFSelect_RetDone
from OCP.Quantity import Quantity_Color, Quantity_TOC_sRGB
from OCP.STEPCAFControl import STEPCAFControl_Writer
from OCP.TCollection import TCollection_ExtendedString
from OCP.TDocStd import TDocStd_Document
from OCP.TopAbs import TopAbs_FACE
from OCP.TopExp import TopExp_Explorer
from OCP.XCAFDoc import XCAFDoc_DocumentTool, XCAFDoc_ColorSurf
from vtkmodules.util.numpy_support import vtk_to_numpy
from vtkmodules.vtkIOImage import vtkPNGReader


def fixture(path):
    doc = TDocStd_Document(TCollection_ExtendedString("MDTV-XCAF"))
    shapes = XCAFDoc_DocumentTool.ShapeTool_s(doc.Main())
    colors = XCAFDoc_DocumentTool.ColorTool_s(doc.Main())
    for i, rgb in enumerate([(1, 0, 0), (0, 0.5, 1), None]):
        part = BRepPrimAPI_MakeBox(gp_Pnt(i * 12, 0, 0), 10, 10, 2).Shape()
        label = shapes.AddShape(part, False)
        if rgb:
            colors.SetColor(label, Quantity_Color(*rgb, Quantity_TOC_sRGB), XCAFDoc_ColorSurf)
        if i == 0:
            # One side of the red solid has its own green face style.
            face = TopExp_Explorer(part, TopAbs_FACE).Current()
            sub = shapes.AddSubShape(label, face)
            colors.SetColor(sub, Quantity_Color(0, 1, 0, Quantity_TOC_sRGB), XCAFDoc_ColorSurf)
    writer = STEPCAFControl_Writer()
    assert writer.Transfer(doc)
    assert writer.Write(str(path)) == IFSelect_RetDone


def main():
    with tempfile.TemporaryDirectory() as work, tempfile.TemporaryFile() as mesh:
        src, dst = Path(work) / "parts.step", Path(work) / "image.png"
        fixture(src)
        fd = mesh.fileno()

        def run(tool, *args):
            cmd = [sys.executable, "-IB", str(Path(__file__).with_name(tool)), "--mesh-fd", str(fd), *map(str, args)]
            result = subprocess.run(cmd, capture_output=True, pass_fds=(fd,))
            assert result.returncode == 0, (result.stderr, result.stdout)

        run("cad-mesh", "--format", "step", "--max-triangles", 36, "--source-colors", src)
        data = os.pread(fd, 2000, 0)
        assert len(data) == 36 * 40
        centers = np.frombuffer(data, dtype="<f4", count=36 * 9).reshape(36, 3, 3).mean(axis=1)
        colors = np.frombuffer(data, dtype=np.uint8, offset=36 * 36).reshape(36, 4)
        for i, rgb in enumerate([(255, 0, 0, 1), (0, 128, 255, 1), (0, 0, 0, 0)]):
            group = colors[(centers[:, 0] // 12) == i]
            assert len(group) == 12
            if i == 0:
                green = np.all(group == [0, 255, 0, 1], axis=1)
                assert green.sum() == 2, group
                group = group[~green]
            assert np.allclose(group, rgb, atol=0.51), group

        def frame(mode, *extra):
            run("cad-render", "--color", "source", "--render-mode", mode, "--view", "top", "--size", 256, *extra, dst)
            reader = vtkPNGReader()
            reader.SetFileName(str(dst))
            reader.Update()
            pixels = vtk_to_numpy(reader.GetOutput().GetPointData().GetScalars()).reshape(256, 256, -1)
            return pixels[:, :, :3].astype(int)

        def render(mode, *extra):
            return frame(mode, *extra)[128, [48, 128, 208]]

        for mode in ("technical", "realistic"):
            red, blue, plain = render(mode)
            assert red[0] > red[1] + 45 and blue[2] > blue[0] + 45, (mode, red, blue)
            assert np.ptp(plain) < 40 and plain.max() < 245, plain

        # The request order differs from solid order. The middle solid
        # keeps its source color, and the two outside solids override it.
        overrides = [{"body": 2, "material": "copper", "color": "natural", "finish": "polished"},
                     {"body": 0, "color": "black", "finish": "matte_powder_coat"}]
        run("cad-mesh", "--format", "step", "--max-triangles", 36, "--source-colors",
            "--body-indices", "[2,0]", src)
        data = os.pread(fd, 2000, 0)
        styles = np.frombuffer(data, dtype=np.uint8, offset=36 * 36).reshape(36, 4)
        for i, index in enumerate([2, 0, 1]):
            assert np.all((styles[centers[:, 0] // 12 == i, 3] >> 1) == index)
        for mode in ("technical", "realistic"):
            black, blue, copper = render(mode, "--body-surfaces", json.dumps(overrides))
            assert black.max() < 130 and np.ptp(black) < 40, (mode, black)
            assert blue[2] > blue[0] + 45 and copper[0] > copper[2] + 15, (mode, blue, copper)

        # Both metal finishes share shader code. Their uniforms must remain
        # independent when drawn together, including with STEP colors.
        overrides = [{"body": 2, "finish": "brushed", "color": "natural"},
                     {"body": 0, "finish": "sandblasted", "color": "natural"}]
        mixed = frame("realistic", "--body-surfaces", json.dumps(overrides))
        for x, directional in ((48, False), (208, True)):
            patch = mixed[106:150, x - 20:x + 20].mean(axis=2)
            dy, dx = [np.abs(np.diff(patch, axis=i)).mean() for i in (0, 1)]
            if directional:
                assert dy > max(1, 3 * dx), (dx, dy)
            else:
                assert min(dx, dy) > 1 and 0.6 < dx / dy < 1.6, (dx, dy)
        assert mixed[128, 128, 2] > mixed[128, 128, 0] + 45
    print("ok")


if __name__ == "__main__":
    main()
