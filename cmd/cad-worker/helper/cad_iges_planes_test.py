"""Only hidden, unbounded IGES reference planes may be omitted in a preview."""
from importlib.machinery import SourceFileLoader
from pathlib import Path
from unittest.mock import Mock

from OCP.BRep import BRep_Builder
from OCP.BRepBuilderAPI import BRepBuilderAPI_MakeFace
from OCP.BRepMesh import BRepMesh_IncrementalMesh
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.TopoDS import TopoDS_Compound
from OCP.gp import gp_Pln

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def main():
    reader = Mock()
    lookup = reader.WS().TransferReader().EntityFromShapeResult
    entity = lookup.return_value
    correct = dict(TypeNumber=108, FormNumber=0, BlankStatus=1, SubordinateStatus=2, HasBoundingCurve=False)
    for key, value in correct.items():
        getattr(entity, key).return_value = value

    def bounded():
        return BRepBuilderAPI_MakeFace(gp_Pln(), 0, 10, 0, 20).Face()

    surface = bounded()
    BRepMesh_IncrementalMesh(surface, 0.01)

    def retry(*extra):
        builder = BRep_Builder()
        shape = TopoDS_Compound()
        builder.MakeCompound(shape)
        for face in (surface, *extra):
            builder.Add(shape, face)
        return mesh.without_hidden_planes(reader, shape, 1 + len(extra), 1)

    plane = BRepBuilderAPI_MakeFace(gp_Pln()).Face()
    assert mesh.face_survey(retry(plane)) == (1, 1, 2)
    assert retry(plane, bounded()) is None
    assert retry(plane, BRepPrimAPI_MakeBox(1, 1, 1).Shape()) is None
    for key, value in correct.items():
        getattr(entity, key).return_value = int(not value)
        assert retry(plane) is None, key
        getattr(entity, key).return_value = value
    lookup.return_value = None
    assert retry(plane) is None


if __name__ == "__main__":
    main()
