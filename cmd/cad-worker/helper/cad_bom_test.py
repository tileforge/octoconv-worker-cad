"""XDE regression cases for nested occurrences, grouping and mass."""

import math
from pathlib import Path
import runpy
from tempfile import TemporaryDirectory
from unittest.mock import patch
import cad_bom as bom
from OCP.XCAFDoc import XCAFDoc_DocumentTool as D
from OCP.STEPCAFControl import STEPCAFControl_Reader as R, STEPCAFControl_Writer as W
from OCP.TDataStd import TDataStd_Name
from OCP.TCollection import TCollection_ExtendedString as E, TCollection_HAsciiString as H
from OCP.TDocStd import TDocStd_Document
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox, BRepPrimAPI_MakeCylinder
from OCP.TopLoc import TopLoc_Location
from OCP.gp import gp_Trsf, gp_Vec, gp_Pnt
from OCP.TopoDS import TopoDS_Compound
from OCP.BRep import BRep_Builder
from OCP.IFSelect import IFSelect_RetDone


def doc():
    return TDocStd_Document(E("MDTV-XCAF"))


def loc(x=0, y=0, z=0):
    tr = gp_Trsf()
    tr.SetTranslation(gp_Vec(x, y, z))
    return TopLoc_Location(tr)


def named(label, name):
    TDataStd_Name.Set_s(label, E(name, True))
    return label


def fixture(path, n=2, reverse=False):
    d = doc()
    st = D.ShapeTool_s(d.Main())
    mt = D.MaterialTool_s(d.Main())

    def part(shape, name, material=None, density=None):
        label = named(st.AddShape(shape, False), name)
        if material:
            mt.SetMaterial(label, H(material), H(""), density, H("density"), H("MASS_DENSITY_MEASURE"))
        return label

    b = BRep_Builder()
    shape = TopoDS_Compound()
    b.MakeCompound(shape)
    for x in (0, 30):
        b.Add(shape, BRepPrimAPI_MakeBox(gp_Pnt(x, 0, 0), 10, 10, 5).Shape())
    plate = part(shape, "Twin", "Aluminum", 2.7)
    block = part(BRepPrimAPI_MakeBox(40, 20, 10).Shape(), "Block", "Steel", 7.85)
    bolt = part(BRepPrimAPI_MakeCylinder(3, 8).Shape(), "Pin")
    sub = named(st.NewShape(), "Holder")
    st.AddComponent(sub, block, loc())
    for i in range(n):
        st.AddComponent(sub, bolt, loc(7 + 11 * i, 10, 10))
    root = named(st.NewShape(), "Machine")
    st.AddComponent(root, plate, loc(0, 25))
    for i in [1, 0] if reverse else [0, 1]:
        named(st.AddComponent(root, sub, loc(0, 40 * i)), f"Sub {i + 1}")
    st.UpdateAssemblies()
    w = W()
    if hasattr(w, "SetMaterialMode"):
        w.SetMaterialMode(True)
    assert w.Transfer(d)
    assert w.Write(path) == IFSelect_RetDone
    data = Path(path).read_text()
    Path(path).write_text(data.replace("PRODUCT('Pin','Pin'", "PRODUCT('0042','Pin'"))
    return d


def load(path):
    d = doc()
    r = R()
    bom.configure(r)
    r.SetPropsMode(False)
    assert r.ReadFile(path) == IFSelect_RetDone and r.Transfer(d)
    return d, r.Reader().OneShape()


def check():
    compare = runpy.run_path(str(Path(__file__).with_name("cad-diff")))["compare"]
    with TemporaryDirectory() as tmp:
        p, q = tmp + "/a.step", tmp + "/b.step"
        fixture(p)
        d, s = load(p)
        model = bom.inventory(d, s)
        items = {v["name"]: v for v in model["parts"]}
        assert len(items) == len(model["parts"]) == 3
        assert items["Pin"]["number"] == "0042" and items["Pin"]["quantity"] == 4
        assert items["Pin"]["mass_kg"] is None and model["total_mass_kg"] is None
        assert items["Block"]["quantity"] == 2 and items["Block"]["material"] == "Steel"
        assert math.isclose(items["Block"]["mass_kg"], 0.0628)
        assert math.isclose(items["Block"]["density_kg_m3"], 7850)
        assert items["Twin"]["quantity"] == 1
        leaves = [node for node in model["nodes"] if "part" in node]
        assert len(leaves) == 7 and len(model["nodes"]) == 10
        assert sorted(body for n in leaves for body in n["bodies"]) == list(range(1, 9))
        assert next(n for n in leaves if model["parts"][n["part"]]["name"] == "Twin")["bodies"] == [1, 2]
        with patch.object(bom, "MAX_OCCURRENCES", 2):
            assert bom.extract(d, s)["status"] == "limit"
        # Two definitions can carry the same designation. Changing traversal
        # order alone must not report additions or removals.
        steel = items["Block"]
        iron = dict(steel, material="Iron")

        def snapshot(*rows):
            return {"status": "ok", "current": {"parts": rows}}

        assert not bom.compare(snapshot(steel, iron), snapshot(iron, steel))["changes"]
        edits = bom.compare(snapshot(steel, iron), snapshot(iron, dict(steel, quantity=3)))["changes"]
        assert edits == [{"before": 0, "after": 1, "fields": ["quantity"]}]
        rounded = snapshot(
            dict(iron, mass_kg=iron["mass_kg"] + 1e-9), dict(steel, mass_kg=steel["mass_kg"] - 1e-9)
        )
        assert not bom.compare(snapshot(steel, iron), rounded)["changes"]
        unidentified = dict(steel, name=None, number=None, geometry_key=None, mass_kg=None)
        unknown = bom.compare(snapshot(unidentified), snapshot(unidentified))
        assert [row["fields"] for row in unknown["changes"]] == [["removed"], ["added"]]
        fixture(q, reverse=True)
        same = compare(p, q, False)[0]["bom"]
        assert not same["changes"]
        fixture(q, n=3)
        delta = compare(p, q, False)[0]["bom"]
        (change,) = delta["changes"]
        assert change["fields"] == ["quantity"]
        assert delta["before"]["parts"][change["before"]]["quantity"] == 4
        assert delta["current"]["parts"][change["after"]]["quantity"] == 6
        reverse = compare(q, p, False)[0]["bom"]
        assert reverse["current"]["parts"][reverse["changes"][0]["after"]]["quantity"] == 4
        # CAD Diff's common/added/removed nodes are never BOM body IDs.
        assert delta["before"] == model


if __name__ == "__main__":
    check()
