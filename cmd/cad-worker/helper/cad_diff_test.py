"""Run inside the model engine image with python -IB cad_diff_test.py."""
from math import isclose, radians
from pathlib import Path
import runpy
from tempfile import TemporaryDirectory

from OCP.BRep import BRep_Builder
from OCP.BRepAlgoAPI import BRepAlgoAPI_Cut
from OCP.BRepBuilderAPI import BRepBuilderAPI_MakeEdge
from OCP.TopoDS import TopoDS_Compound
from OCP.TopLoc import TopLoc_Location
from OCP.BRepBuilderAPI import BRepBuilderAPI_Transform
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox, BRepPrimAPI_MakeCylinder
from OCP.gp import gp_Ax1, gp_Ax2, gp_Dir, gp_Pnt, gp_Trsf, gp_Vec
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Writer

diff = runpy.run_path(str(Path(__file__).with_name("cad-diff")))


def group(*children):
    builder = BRep_Builder()
    result = TopoDS_Compound()
    builder.MakeCompound(result)
    for child in children:
        builder.Add(result, child)
    return result


def place(shape, x, y=0, z=0):
    placement = gp_Trsf()
    placement.SetTranslation(gp_Vec(x, y, z))
    return shape.Moved(TopLoc_Location(placement))


def cube(x=0):
    return BRepPrimAPI_MakeBox(gp_Pnt(x, 0, 0), 10, 10, 10).Shape()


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

    # Splitting material, changing export order and duplicating instances
    # must not by themselves create highlighted geometry.
    save(BRepPrimAPI_MakeBox(20, 10, 10).Shape(), before)
    for pair, count, overlap in [
        (group(cube(10), cube()), 2, 0),
        (group(cube(5), cube(10), cube()), 3, 1000),
        (group(cube(), cube(10), cube()), 3, 1000),
    ]:
        save(pair, after)
        report, layers = diff["compare"](before, after, False)
        assert not report["changed"] and isclose(report["common_mm3"], 2000)
        assert report["after"]["solid_count"] == count
        assert isclose(report["after"]["overlap_mm3"], overlap)
        assert not report["after"]["ignored_curves_or_points"]

    unit = cube()
    nested = place(group(unit, place(unit, 30)), 3, 12, 35)
    base = group(plate(), nested)
    save(base, before)
    for revision, auto, plus, minus in [
        (group(nested, plate()), False, 0, 0),
        (move(base), True, 0, 0),
        (group(plate(), place(unit, 3, 12, 35), place(unit, 35, 12, 35)), False, 200, 200),
        (move(group(plate(), place(unit, 3, 12, 35), place(unit, 35, 12, 35))), True, 200, 200),
        (group(base, place(cube(), 200)), True, 1000, 0),
        (plate(), False, 0, 2000),
    ]:
        save(revision, after)
        report, layers = diff["compare"](before, after, auto)
        assert report["before"]["solid_count"] == 3
        assert len(report["before"]["solids"]) == 3
        assert isclose(report["added_mm3"], plus, abs_tol=1e-5), report
        assert isclose(report["removed_mm3"], minus, abs_tol=1e-5), report
        assert bool(plus or minus) == report["changed"]

    # Repeated instances have no unique volume anchor. The added instance
    # shifts the assembly centre and the revision may also reorder the parts.
    triple = [unit, place(unit, 30), place(unit, 0, 50)]
    save(group(*triple), before)
    four = group(place(unit, 200), *reversed(triple))
    for revision in [place(four, 1000, 1000, 1000), move(four)]:
        save(revision, after)
        report, _ = diff["compare"](before, after, True)
        assert isclose(report["common_mm3"], 3000, abs_tol=1e-5), report["common_mm3"]
        assert isclose(report["added_mm3"], 1000, abs_tol=1e-5)
        assert not report["removed"]
        report, _ = diff["compare"](after, before, True)
        assert isclose(report["removed_mm3"], 1000, abs_tol=1e-5)
        assert not report["added"]

    save(cube(), before)
    # Bound import work before validation or boolean operations.
    save(group(*(place(unit, 12*i) for i in range(diff["MAX_SOLIDS"]+1))), after)
    try:
        diff["read_step"](after)
        raise AssertionError("accepted oversized assembly")
    except OverflowError:
        pass
    line = BRepBuilderAPI_MakeEdge(gp_Pnt(500, 0, 0), gp_Pnt(600, 0, 0)).Shape()
    save(group(line, cube()), after)
    report, _ = diff["compare"](before, after, False)
    assert report["after"]["ignored_curves_or_points"] and not report["changed"]
    assert report["after"]["bounds_mm"][1][0] == 10
    face = next(diff["parts"](place(cube(), 40), diff["TopAbs_FACE"]))
    for unsupported in [line, group(cube(), face)]:
        save(unsupported, after)
        try:
            diff["compare"](before, after, False)
            raise AssertionError("accepted partial or non-solid model")
        except diff["UnsupportedPart"]:
            pass
