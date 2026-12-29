"""Run inside the model engine image with python -IB cad_diff_test.py."""
from math import isclose, radians
from pathlib import Path
import runpy
from tempfile import TemporaryDirectory

from OCP.BRepAlgoAPI import BRepAlgoAPI_Cut, BRepAlgoAPI_Fuse
from OCP.BRepBuilderAPI import BRepBuilderAPI_Transform
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox, BRepPrimAPI_MakeCylinder
from OCP.gp import gp_Ax1, gp_Ax2, gp_Dir, gp_Pnt, gp_Trsf, gp_Vec
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Writer

diff = runpy.run_path(str(Path(__file__).with_name("cad-diff")))


def plate(height=8, shift=0):
    shape = BRepPrimAPI_MakeBox(120, 80, height).Shape()
    for x, y, r in [(14,14,5), (14,66,5), (106,14,5), (106,66,5), (44+shift,36,12), (93,50,8)]:
        axis = gp_Ax2(gp_Pnt(x, y, -1), gp_Dir(0, 0, 1))
        shape = BRepAlgoAPI_Cut(shape, BRepPrimAPI_MakeCylinder(axis, r, height+2).Shape()).Shape()
    return shape


def save(shape, path):
    writer = STEPControl_Writer()
    assert writer.Transfer(shape, STEPControl_AsIs) == IFSelect_RetDone
    assert writer.Write(path) == IFSelect_RetDone


def move(shape):
    tr = gp_Trsf()
    tr.SetRotation(gp_Ax1(gp_Pnt(0, 0, 0), gp_Dir(1, 2, 3)), radians(38))
    tr.SetTranslationPart(gp_Vec(33, 141, 40))
    return BRepBuilderAPI_Transform(shape, tr, True).Shape()


with TemporaryDirectory() as tmp:
    before, after = tmp + "/a.step", tmp + "/b.step"
    save(plate(), before)
    for shape, align, added, removed in [
        (plate(), False, 0, 0),
        (plate(10), False, 17264.778925, 0),
        (plate(8, 2), False, 383.555091, 383.555091),
        (move(plate()), False, 69059.115702, 69059.115702),
        (move(plate()), True, 0, 0),
        (move(plate(8, 2)), True, 383.555091, 383.555091),
    ]:
        save(shape, after)
        report, layers = diff["compare"](before, after, align)
        assert report["changed"] == bool(added or removed)
        assert isclose(report["added_mm3"], added, abs_tol=1e-5)
        assert isclose(report["removed_mm3"], removed, abs_tol=1e-5)
        assert set(diff["meshes"](layers, report["mesh_origin_mm"])) == {i for i in layers if layers[i]}
    far = BRepPrimAPI_MakeBox(gp_Pnt(1e8, 1e8, 1e8), 1, 1, 1).Shape()
    save(far, before)
    save(far, after)
    report, layers = diff["compare"](before, after, False)
    origin = report["mesh_origin_mm"]
    assert origin == [100000000.5] * 3
    vertices = diff["meshes"](layers, origin)[1].reshape(-1, 3)
    assert (vertices.max(axis=0) - vertices.min(axis=0)).tolist() == [1, 1, 1]
    save(BRepAlgoAPI_Fuse(plate(), move(plate())).Shape(), after)
    try:
        diff["compare"](before, after, False)
        raise AssertionError("accepted multi-solid STEP")
    except diff["UnsupportedPart"]:
        pass
