"""Run in the Linux model image with Python -IB."""

import runpy
from math import isclose
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

import cad_holes as h
import cad_recesses as r

from OCP.BRepAlgoAPI import BRepAlgoAPI_Cut, BRepAlgoAPI_Fuse
from OCP.BRepFilletAPI import BRepFilletAPI_MakeFillet
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox, BRepPrimAPI_MakeCylinder
from OCP.BRepAdaptor import BRepAdaptor_Curve
from OCP.TopoDS import TopoDS
from OCP.TopAbs import TopAbs_EDGE
from OCP.gp import gp_Ax2, gp_Dir, gp_Pnt
from cad_holes import parts


def box(x, y, z, length, w, h):
    return BRepPrimAPI_MakeBox(gp_Pnt(x, y, z), length, w, h).Shape()


def cylinder(x, y, z, r, h):
    return BRepPrimAPI_MakeCylinder(gp_Ax2(gp_Pnt(x, y, z), gp_Dir(0, 0, 1)), r, h).Shape()


def rounding(shape, r, pick):
    f = BRepFilletAPI_MakeFillet(shape)
    seen = set()
    for item in parts(shape, TopAbs_EDGE):
        if hash(item) in seen:
            continue
        seen.add(hash(item))
        edge = TopoDS.Edge(item)
        c = BRepAdaptor_Curve(edge)
        a, b = c.Value(c.FirstParameter()), c.Value(c.LastParameter())
        if pick(a, b):
            f.Add(r, edge)
    f.Build()
    assert f.IsDone()
    return f.Shape()


def capsule(x, y, z, length, w, h):
    a, b = x - (length - w) / 2, x + (length - w) / 2
    s = box(a, y - w / 2, z, b - a, w, h)
    for u in (a, b):
        s = BRepAlgoAPI_Fuse(s, cylinder(u, y, z, w / 2, h)).Shape()
    return s


def plate(new=False):
    s = box(0, 0, 0, 144, 90, 18)
    s = rounding(s, 5 if new else 3, lambda a, b: a.Y() == b.Y() == 0 and a.Z() == b.Z() == 18)
    depth = 11 if new else 7
    tool = box(13, 39, 18 - depth, 56, 36, depth + 1)
    tool = rounding(tool, 7 if new else 4, lambda a, b: a.X() == b.X() and a.Y() == b.Y())
    tools = [
        tool,
        box(88, 43, 13, 38, 26, 6),
        capsule(42, 20, -1, 54, 14 if new else 10, 20),
        capsule(109, 22, 12, 44 if new else 32, 10, 8),
        cylinder(79, 19, -1, 5, 21),
    ]
    for t in tools:
        s = BRepAlgoAPI_Cut(s, t).Shape()
    return s


def channel():
    return BRepAlgoAPI_Cut(box(0, 0, 0, 85, 52, 16), box(-1, 14, 9, 87, 12, 14)).Shape()


def bracket(radius):
    s = BRepAlgoAPI_Fuse(box(0, 0, 0, 86, 55, 10), box(0, 0, 10, 86, 11, 28)).Shape()
    return rounding(s, radius, lambda a, b: a.Y() == b.Y() == 11 and a.Z() == b.Z() == 10)


def check():
    helper = Path(__file__).parent
    tools = runpy.run_path(str(helper / "cad_holes_test.py"))
    compare = runpy.run_path(str(helper / "cad-diff"))["compare"]
    orig = plate()
    for model in [orig, tools["move"](orig), tools["mirror"](orig)]:
        f = h.analyse_model(model)
        assert f["machining_status"] == "ok" and len(f["holes"]) == 1
        assert len(f["pockets"]) == 2 and len(f["slots"]) == 2
        rounded, plain = sorted(f["pockets"], key=lambda p: -p["radius_mm"])
        assert isclose(rounded["length_mm"], 56) and isclose(rounded["width_mm"], 36)
        assert isclose(rounded["radius_mm"], 4) and isclose(rounded["depth_mm"], 7)
        assert plain["radius_mm"] == 0 and isclose(plain["depth_mm"], 5)
        blind, through = sorted(f["slots"], key=lambda s: s["type"])
        assert blind["type"] == "blind" and isclose(blind["length_mm"], 32) and isclose(blind["depth_mm"], 6)
        assert (
            through["type"] == "through"
            and isclose(through["length_mm"], 54)
            and isclose(through["width_mm"], 10)
        )
        (fillet,) = f["fillets"]
        assert fillet["type"] == "convex" and isclose(fillet["radius_mm"], 3)
        assert isclose(fillet["angle_deg"], 90) and isclose(fillet["length_mm"], 144)
    (open_cut,) = h.analyse_model(channel())["slots"]
    assert (
        open_cut["type"] == "open" and isclose(open_cut["width_mm"], 12) and isclose(open_cut["depth_mm"], 7)
    )
    (inside,) = h.analyse_model(bracket(3))["fillets"]
    assert inside["type"] == "concave"
    # The wall of a bore, a boss, an interrupted hole, a through window
    # and a square plate are not additional pockets, slots or fillets.
    stock = box(0, 0, 0, 60, 60, 15)
    for model in [
        stock,
        cylinder(0, 0, 0, 10, 15),
        BRepAlgoAPI_Cut(stock, cylinder(30, 30, -1, 8, 17)).Shape(),
        BRepAlgoAPI_Cut(stock, cylinder(0, 30, -1, 8, 17)).Shape(),
        BRepAlgoAPI_Fuse(stock, box(9, 9, 14, 18, 20, 7)).Shape(),
        BRepAlgoAPI_Cut(stock, box(5, 6, -1, 32, 24, 19)).Shape(),
    ]:
        f = h.analyse_model(model)
        assert not any(f[k + "s"] for k in r.GROUPS), f
    with patch.object(r, "MAX_ITEMS", 1):
        f = h.analyse_model(orig)
        assert f["status"] == "ok" and len(f["holes"]) == 1 and f["machining_status"] == "limit"
    with TemporaryDirectory() as tmp:
        p, q = tmp + "/a.step", tmp + "/b.step"
        tools["write"](orig, p)
        for other, automatic in [(plate(True), False), (tools["move"](plate(True)), True)]:
            tools["write"](other, q)
            f = compare(p, q, automatic)[0]["features"]
            assert not f["changes"] and not f["chamfer_changes"]
            assert [c["fields"] for c in f["pocket_changes"]] == [["depth", "radius"]]
            assert sorted(c["fields"] for c in f["slot_changes"]) == [["length"], ["width", "radius"]]
            assert [c["fields"] for c in f["fillet_changes"]] == [["radius"]]
        tools["write"](tools["move"](orig), q)
        f = compare(p, q, True)[0]["features"]
        assert not any(f[k + "_changes"] for k in r.GROUPS)
        tools["write"](bracket(3), p)
        tools["write"](bracket(6), q)
        f = compare(p, q, False)[0]["features"]
        assert [c["fields"] for c in f["fillet_changes"]] == [["radius"]]


if __name__ == "__main__":
    check()
