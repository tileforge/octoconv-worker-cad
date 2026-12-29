from math import radians, tan
from OCP.BRepPrimAPI import (
    BRepPrimAPI_MakeBox,
    BRepPrimAPI_MakeCylinder,
    BRepPrimAPI_MakeCone,
    BRepPrimAPI_MakePrism,
)
from OCP.BRepBuilderAPI import BRepBuilderAPI_MakePolygon, BRepBuilderAPI_MakeFace
from OCP.BRepAlgoAPI import BRepAlgoAPI_Cut
from OCP.gp import gp_Pnt, gp_Dir, gp_Ax2, gp_Vec


def ax(x, y, z, d=1):
    return gp_Ax2(gp_Pnt(x, y, z), gp_Dir(0, 0, d))


def cut(s, t):
    return BRepAlgoAPI_Cut(s, t.Shape()).Shape()


def hole(s, x, y, base, r=4):
    return cut(s, BRepPrimAPI_MakeCylinder(ax(x, y, base), r, 18 - base))


def entry(s, x, y, r, depth, angle=90, level=16):
    return cut(
        s,
        BRepPrimAPI_MakeCone(
            ax(x, y, level - depth), r, r + (depth + 1) * tan(radians(angle / 2)), depth + 1
        ),
    )


def point(s, x, y, z, r=4, angle=118):
    h = r / tan(radians(angle / 2))
    return cut(s, BRepPrimAPI_MakeCone(ax(x, y, z, -1), r, 0, h))


def bevel(s, width, drop):
    poly = BRepBuilderAPI_MakePolygon()
    for p in [(-1, -width, 16 + drop), (-1, -width, 16 - 2 * drop), (-1, 2 * width, 16 + drop)]:
        poly.Add(gp_Pnt(*p))
    poly.Close()
    face = BRepBuilderAPI_MakeFace(poly.Wire()).Face()
    return cut(s, BRepPrimAPI_MakePrism(face, gp_Vec(122, 0, 0)))


def plate(new=False):
    s = BRepPrimAPI_MakeBox(120, 76, 16).Shape()
    for x in [17, 56, 96]:
        s = hole(s, x, 18, -1)
    s = entry(s, 17, 18, 4, 5 if new else 3)
    s = hole(s, 56, 18, 10 if new else 12, 9 if new else 8)
    s = entry(s, 96, 18, 4, 1.5 if new else 0.75)
    s = hole(s, 22, 54, 6)
    s = point(s, 22, 54, 6, angle=135 if new else 118)
    s = hole(s, 65, 52, 5)
    s = hole(s, 98, 51, -1, 6)
    return bevel(s, 2 if new else 1, 2 if new else 1)


def test_profiles():
    import runpy
    from math import isclose
    from pathlib import Path
    from tempfile import TemporaryDirectory

    import cad_holes as h

    helper = Path(__file__).parent
    fixtures = runpy.run_path(str(helper / "cad_holes_test.py"))
    compare = runpy.run_path(str(helper / "cad-diff"))["compare"]
    original, revised = plate(), plate(True)
    for shape in (original, fixtures["mirror"](original), fixtures["move"](original)):
        f = h.analyse_model(shape)
        assert len(f["holes"]) == 6
        items = [p for hole_data in f["holes"] for p in hole_data.get("profile", [])]
        assert sorted(s["kind"] for s in items) == [
            "counterbore",
            "countersink",
            "countersink",
            "drill_point",
        ]
        sink, small = sorted(
            (s for s in items if s["kind"] == "countersink"), key=lambda s: -s["diameter_mm"]
        )
        assert isclose(sink["diameter_mm"], 14) and isclose(sink["angle_deg"], 90)
        assert isclose(small["depth_mm"], 0.75)
        (pilot,) = [v for v in f["holes"] if any(s["kind"] == "counterbore" for s in v.get("profile", []))]
        assert isclose(pilot["depth_mm"], 12) and isclose(pilot["total_depth_mm"], 16)
        assert isclose(pilot["profile"][0]["diameter_mm"], 16)
        (drilled,) = [v for v in f["holes"] if v["type"] == "blind" and v.get("profile")]
        assert isclose(drilled["profile"][0]["angle_deg"], 118)
        assert isclose(drilled["total_depth_mm"], 10 + 4 / tan(radians(59)))
        (strip,) = f["chamfers"]
        assert isclose(strip["angle_deg"], 45) and isclose(strip["length_mm"], 120)
        assert all(isclose(x, 1) for x in strip["setbacks_mm"])

    blank = BRepPrimAPI_MakeBox(120, 76, 16).Shape()
    assert not h.analyse_model(blank)["chamfers"]
    assert not h.analyse_model(BRepPrimAPI_MakeCone(8, 4, 6).Shape())["holes"]
    assert not h.analyse_model(entry(hole(blank, 0, 18, -1), 0, 18, 4, 2))["holes"]
    # A lip bevel on a counterbore and a conical bottom form one blind bore.
    recess = hole(point(hole(blank, 25, 25, 5), 25, 25, 5), 25, 25, 12, 8)
    combined = entry(recess, 25, 25, 8, 1)
    (composite,) = h.analyse_model(combined)["holes"]
    assert [p["kind"] for p in composite["profile"]] == ["counterbore", "countersink", "drill_point"]
    assert isclose(composite["total_depth_mm"], 11 + 4 / tan(radians(59)))
    # The large conical rim may itself be the inner loop of a shoulder.
    stepped = hole(entry(hole(blank, 25, 25, -1), 25, 25, 4, 2, level=12), 25, 25, 12, 9)
    (compound,) = h.analyse_model(stepped)["holes"]
    assert isclose(compound["total_depth_mm"], 16), compound["total_depth_mm"]
    assert [p["kind"] for p in compound["profile"]] == ["countersink", "counterbore"]
    # Two concentric annuli form a single stepped hole, not three bores.
    nested = hole(hole(hole(blank, 25, 25, -1), 25, 25, 8, 6), 25, 25, 12, 9)
    (pilot,) = h.analyse_model(nested)["holes"]
    assert isclose(pilot["depth_mm"], 8) and isclose(pilot["total_depth_mm"], 16)
    assert [p["diameter_mm"] for p in pilot["profile"]] == [12, 18]

    def two_ends(bottom, top):
        s = hole(blank, 50, 30, -1)
        s = cut(s, BRepPrimAPI_MakeCylinder(ax(50, 30, -1), 6, 1 + bottom))
        return hole(s, 50, 30, 16 - top, 6)

    identity = [[1, 0, 0], [0, 1, 0], [0, 0, 1]]
    shifted = h.analyse([two_ends(2, 4)], [two_ends(3, 3)], identity, [0, 0, 0])
    assert shifted["profile_changes"] == [{"before": 0, "after": 0}]
    assert shifted["changes"] == [{"before": 0, "after": 0, "fields": ["position"]}], shifted["changes"]
    shorter = h.analyse([two_ends(2, 4)], [two_ends(3, 4)], identity, [0, 0, 0])
    assert shorter["changes"][0]["fields"] == ["depth"]

    with TemporaryDirectory() as tmp:
        p, q = tmp + "/a.step", tmp + "/b.step"
        fixtures["write"](original, p)
        for rev, align in [(revised, False), (fixtures["move"](revised), True)]:
            fixtures["write"](rev, q)
            doc, _ = compare(p, q, align)
            f = doc["features"]
            assert len(f["holes"]) == 6 and len(f["profile_changes"]) == 4
            assert len(f["changes"]) == 3 and all(c["fields"] == ["depth"] for c in f["changes"])
            assert f["chamfer_changes"] == [{"before": 0, "after": 0, "fields": ["geometry"]}]
        fixtures["write"](fixtures["move"](original), q)
        f = compare(p, q, True)[0]["features"]
        assert not f["changes"] and not f["profile_changes"] and not f["chamfer_changes"]


if __name__ == "__main__":
    test_profiles()
