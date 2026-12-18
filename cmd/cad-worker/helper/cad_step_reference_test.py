"""The OCCT reference for a retry must describe the entire STEP assembly."""
import tempfile
from importlib.machinery import SourceFileLoader
from pathlib import Path
from unittest.mock import patch

from OCP.BRep import BRep_Builder
from OCP.BRepBuilderAPI import BRepBuilderAPI_MakeEdge, BRepBuilderAPI_MakeVertex
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Reader, STEPControl_Writer
from OCP.TopAbs import TopAbs_FACE
from OCP.TopExp import TopExp_Explorer
from OCP.TopoDS import TopoDS_Compound
from OCP.gp import gp_Pnt

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def check_unit_references():
    mm = b"#12 = (LENGTH_UNIT() SI_UNIT(.MILLI.,.METRE.));"
    inch = b"#12 = (LENGTH_UNIT() CONVERSION_BASED_UNIT('INCH',#14));"
    assert mesh.length_unit_of(mm, b"12") == ("mm", "millimetre")
    assert mesh.length_unit_of(mm, b"1") is None
    for prefix in (b"X", b"7", b"z"):
        assert mesh.length_unit_of(prefix + inch + b"\n" + mm, b"12") == ("mm", "millimetre")
    assert mesh.length_unit_of(b"\r\n" + inch + mm, b"12") == ("inch", "INCH")


def main():
    check_unit_references()
    with tempfile.TemporaryDirectory() as tmp:
        src = str(Path(tmp) / "pair.step")
        writer = STEPControl_Writer()
        for side, offset in [(1, 0), (2, 10)]:
            box = BRepPrimAPI_MakeBox(gp_Pnt(offset, 0, 0), side, 3, 4).Shape()
            assert writer.Transfer(box, STEPControl_AsIs) == IFSelect_RetDone
        assert writer.Write(src) == IFSelect_RetDone
        reader = STEPControl_Reader()
        assert reader.ReadFile(src) == IFSelect_RetDone
        assert reader.TransferRoots() == reader.NbRootsForTransfer()
        shape = reader.OneShape()
        expected = mesh.document_box(shape)
        with patch.object(mesh, "document_box", wraps=mesh.document_box) as measured:
            ref = mesh.step_reference(reader, shape, src)
            assert measured.call_count == 2
        assert ref["draft"]["bbox"] == dict(zip(("min", "max"), expected))
        boxes = ref["draft"]["bodies"]
        tip = gp_Pnt(50, 10, 20)
        for extra in [BRepBuilderAPI_MakeVertex(tip).Vertex(),
                      BRepBuilderAPI_MakeEdge(gp_Pnt(30, 0, 0), tip).Edge()]:
            compound = TopoDS_Compound()
            builder = BRep_Builder()
            builder.MakeCompound(compound)
            builder.Add(compound, shape)
            builder.Add(compound, extra)
            bounds = mesh.step_reference_box(compound, boxes)
            assert bounds == mesh.document_box(compound)
            assert bounds[1][0] >= 50
        assert ref["draft"]["solids"] == ref["draft"]["closed_solids"] == 2
        assert sorted(round(x["volume"], 6) for x in ref["bodies"]) == [12, 24]
        assert sorted(round(x["area"], 6) for x in ref["bodies"]) == [38, 52]
        face = TopExp_Explorer(shape, TopAbs_FACE).Current()
        assert mesh.step_reference(reader, face, src) is None
        with patch.object(mesh, "load_failures", return_value=["missing geometry"]):
            assert mesh.step_reference(reader, shape, src) is None
        with patch.object(mesh, "step_declared", return_value=("inch", "")):
            assert mesh.step_reference(reader, shape, src) is None


if __name__ == "__main__":
    main()
