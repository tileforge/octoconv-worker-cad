"""Failure cases for the local IGES surface retry in the Linux model image."""
from importlib.machinery import SourceFileLoader
from pathlib import Path
from unittest.mock import patch

from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.TopAbs import TopAbs_FACE
from OCP.TopExp import TopExp_Explorer

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def main():
    box = BRepPrimAPI_MakeBox(1, 2, 3).Shape()
    assert not mesh.retry_small_iges_faces(box, 1000, 1, 100)
    face = TopExp_Explorer(box, TopAbs_FACE).Current()
    assert not mesh.retry_small_iges_faces(face, 5, 1, 100)
    assert not mesh.retry_small_iges_faces(face, 1000, 2, 100)
    assert not mesh.retry_small_iges_faces(face, 1000, 1, 1)
    face = TopExp_Explorer(BRepPrimAPI_MakeBox(1, 2, 3).Shape(), TopAbs_FACE).Current()
    with patch.object(mesh, "stats_mass", return_value=([], 1000)):
        assert not mesh.retry_small_iges_faces(face, 1000, 1, 100)
    face = TopExp_Explorer(BRepPrimAPI_MakeBox(1, 2, 3).Shape(), TopAbs_FACE).Current()
    assert mesh.retry_small_iges_faces(face, 1000, 1, 100)
    assert mesh.face_survey(face) == (1, 1, 2)


if __name__ == "__main__":
    main()
