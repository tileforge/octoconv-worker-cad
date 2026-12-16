"""Round-trip STEP colors through the same shared buffer used by the worker."""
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
        for mode in ("technical", "realistic"):
            run("cad-render", "--color", "source", "--render-mode", mode, "--view", "top", "--size", 256, dst)
            reader = vtkPNGReader()
            reader.SetFileName(str(dst))
            reader.Update()
            pixels = vtk_to_numpy(reader.GetOutput().GetPointData().GetScalars()).reshape(256, 256, -1)
            red, blue, plain = pixels[128, [48, 128, 208], :3].astype(int)
            assert red[0] > red[1] + 45 and blue[2] > blue[0] + 45, (mode, red, blue)
            assert np.ptp(plain) < 40 and plain.max() < 245, plain
    print("ok")


if __name__ == "__main__":
    main()
