"""Run with Python in the CAD model image. Uses real placed B-rep solids."""
import os
import signal
import time
from unittest.mock import patch
from math import isclose, pi, cos, sin
import runpy
from pathlib import Path
from tempfile import TemporaryDirectory

from OCP.BRepAlgoAPI import BRepAlgoAPI_Cut, BRepAlgoAPI_Fuse
from OCP.BRepBuilderAPI import BRepBuilderAPI_Transform
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox, BRepPrimAPI_MakeCylinder
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_Writer, STEPControl_AsIs
from OCP.gp import gp_Ax1, gp_Ax2, gp_Dir, gp_Pnt, gp_Trsf, gp_Vec

import cad_holes as h


def cylinder(x, y, z, radius, height):
    return BRepPrimAPI_MakeCylinder(gp_Ax2(gp_Pnt(x, y, z), gp_Dir(0, 0, 1)), radius, height).Shape()


def cut(s, tool):
    return BRepAlgoAPI_Cut(s, tool).Shape()


def plate(radius=3, x=62, depth=5, extra=False):
    s = BRepPrimAPI_MakeBox(110, 70, 12).Shape()
    for cx, cy in [(12, 12), (12, 58), (98, 12), (98, 58)]:
        s = cut(s, cylinder(cx, cy, -1, 4, 14))
    s = cut(s, cylinder(32, 29, -1, radius, 14))
    s = cut(s, cylinder(x, 47, -1, 8, 14))
    s = cut(s, cylinder(75, 20, 12-depth, 5, depth+1))
    if extra:
        s = cut(s, cylinder(43, 54, -1, 4, 14))
    return s


def move(shape):
    tr = gp_Trsf()
    tr.SetRotation(gp_Ax1(gp_Pnt(0, 0, 0), gp_Dir(1, 2, 3)), pi/5)
    tr.SetTranslationPart(gp_Vec(44, 110, -20))
    return BRepBuilderAPI_Transform(shape, tr, True).Shape()


def write(shape, path):
    writer = STEPControl_Writer()
    assert writer.Transfer(shape, STEPControl_AsIs) == IFSelect_RetDone
    assert writer.Write(path) == IFSelect_RetDone


def mirror(shape):
    tr = gp_Trsf()
    tr.SetMirror(gp_Ax2(gp_Pnt(0, 0, 0), gp_Dir(1, 0, 0)))
    return BRepBuilderAPI_Transform(shape, tr, True).Shape()


def test_budget():
    with patch.dict(os.environ, {"CAD_HOLE_CUTOFF_MS": "0"}):
        task = h.HoleTask(lambda: None)
        assert task.pid is None and task.result()["status"] == "unavailable"
    with patch.object(h, "ANALYSIS_SECONDS", 0.08):
        start = time.monotonic()
        task = h.HoleTask(lambda: time.sleep(60))
        assert task.result()["status"] == "unavailable"
        assert time.monotonic()-start < 2
        assert task.pid is None and task.buffer is None
        stopped = h.HoleTask(lambda: os.kill(os.getpid(), signal.SIGSTOP))
        assert stopped.result()["status"] == "unavailable"
        assert stopped.pid is None


def test_holes():
    blank = BRepPrimAPI_MakeBox(110, 70, 12).Shape()
    a, b = plate(), plate(4, 64, 8, True)
    holes = h.detect([a])
    assert h.analyse_model(a)['holes'] == holes
    assert len(holes) == 7
    blind, = (hole for hole in holes if hole["type"] == "blind")
    assert blind["depth_mm"] == 5 and blind["diameter_mm"] == 10
    assert blind["start_mm"] == (75, 20, 12) and blind["axis"] == (0, 0, -1)
    assert len(h.detect([move(a)])) == 7
    mirrored = h.detect([mirror(a)])
    assert len(mirrored) == 7 and sum(x["type"] == "blind" for x in mirrored) == 1
    straight = dict(blind, depth_mm=1000, axis=(0, 0, 1), start_mm=(0, 0, 0), end_mm=(0, 0, 1000))
    direction = (0, sin(1e-5), cos(1e-5))
    tilted = dict(straight, axis=direction, end_mm=tuple(v*1000 for v in direction))
    assert h.changes([straight], [tilted])[0]["fields"] == ["direction"]
    through = dict(straight, type="through")
    flipped = h.transform(through, [[1, 0, 0], [0, -1, 0], [0, 0, -1]], [0, 0, 1000])
    assert not h.changes([through], [flipped])
    assert h.detect([mirror(cylinder(0, 0, 0, 10, 20))]) == []
    assert h.detect([cylinder(0, 0, 0, 10, 20)]) == []  # external cylinder
    assert h.detect([cut(blank, cylinder(0, 32, -1, 6, 20))]) == []  # edge notch
    assert h.detect([cut(blank, cylinder(20, 20, 3, 2, 5))]) == []  # enclosed cavity
    slot = BRepPrimAPI_MakeBox(gp_Pnt(20, 15, -1), 25, 10, 14).Shape()
    for cx in [20, 45]:
        slot = BRepAlgoAPI_Fuse(slot, cylinder(cx, 20, -1, 5, 14)).Shape()
    assert h.detect([cut(blank, slot)]) == []
    assert not h.changes(h.detect([a, a]), h.detect([a, a]))
    assert not h.changes(h.detect([a, b]), h.detect([b, a]))
    assert h.analyse([a] * 37)["status"] == "limit"
    diff = runpy.run_path(str(Path(__file__).with_name("cad-diff")))
    with TemporaryDirectory() as tmp:
        p, q = tmp+"/base.step", tmp+"/revision.step"
        write(a, p)
        for new, auto in [(b, False), (move(b), True)]:
            write(new, q)
            report, _ = diff["compare"](p, q, auto)
            f = report["features"]
            assert len(f["before"]) == 7 and len(f["holes"]) == 8
            assert sorted(c["fields"] for c in f["changes"]) == [["added"], ["depth"], ["diameter"], ["position"]], f
            delta = next(c for c in f["changes"] if c["fields"] == ["diameter"])
            assert isclose(f["before"][delta["before"]]["diameter_mm"], 6)
            assert isclose(f["holes"][delta["after"]]["diameter_mm"], 8)
        write(mirror(a), q)
        report, _ = diff["compare"](p, q, False)
        reflected = report["features"]["holes"]
        assert len(reflected) == 7 and sum(x["type"] == "blind" for x in reflected) == 1
        with patch.dict(os.environ, {"CAD_HOLE_CUTOFF_MS": "0"}):
            report, layers = diff["compare"](p, q, False)
            assert report["features"]["status"] == "unavailable" and layers[2] and layers[3]
        write(move(a), q)
        report, _ = diff["compare"](p, q, True)
        assert report["features"]["changes"] == []


if __name__ == "__main__":
    test_budget()
    test_holes()
