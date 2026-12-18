"""The OCCT reference for a retry must describe the entire STEP assembly."""
import tempfile
from importlib.machinery import SourceFileLoader
from pathlib import Path
from unittest.mock import patch

from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Reader, STEPControl_Writer
from OCP.TopAbs import TopAbs_FACE
from OCP.TopExp import TopExp_Explorer

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def main():
    with tempfile.TemporaryDirectory() as tmp:
        src = str(Path(tmp) / "pair.step")
        writer = STEPControl_Writer()
        for side in (1, 2):
            box = BRepPrimAPI_MakeBox(side, 3, 4).Shape()
            assert writer.Transfer(box, STEPControl_AsIs) == IFSelect_RetDone
        assert writer.Write(src) == IFSelect_RetDone
        reader = STEPControl_Reader()
        assert reader.ReadFile(src) == IFSelect_RetDone
        assert reader.TransferRoots() == reader.NbRootsForTransfer()
        shape = reader.OneShape()
        ref = mesh.step_reference(reader, shape, src)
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
