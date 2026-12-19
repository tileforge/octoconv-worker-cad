"""Shared triangulations keep their placement, winding and body style."""
from importlib.machinery import SourceFileLoader
from pathlib import Path
import tempfile
from unittest.mock import patch

import numpy as np
from OCP.BRep import BRep_Builder
from OCP.BRepMesh import BRepMesh_IncrementalMesh
from OCP.BRepPrimAPI import BRepPrimAPI_MakeSphere
from OCP.TopLoc import TopLoc_Location
from OCP.TopoDS import TopoDS_Compound
from OCP.gp import gp_Ax1, gp_Dir, gp_Pnt, gp_Trsf, gp_Vec

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def main():
    ball = BRepPrimAPI_MakeSphere(2).Shape()
    BRepMesh_IncrementalMesh(ball, 0.01, False, 0.2, False)
    faces, meshed, count = mesh.face_survey(ball)
    assert faces == meshed == 1 and 512 <= count <= mesh.STL_WRITE_CHUNK
    builder = BRep_Builder()
    assembly = TopoDS_Compound()
    builder.MakeCompound(assembly)
    move = gp_Trsf()
    move.SetRotation(gp_Ax1(gp_Pnt(), gp_Dir(1, 0, 0)), 0.2)
    move.SetTranslationPart(gp_Vec(15, 3, 0))
    placed = ball.Moved(TopLoc_Location(move))
    for part in (ball, placed, placed.Reversed()):
        builder.Add(assembly, part)

    def write(reuse):
        with tempfile.TemporaryFile() as f, patch.object(mesh, "face_indices", wraps=mesh.face_indices) as indices:
            actual = mesh.write_faces(assembly, f.fileno(), 3*count, body_indices=(1, 0, 2), reuse=reuse)
            assert actual == 3*count
            assert indices.call_count == (2 if reuse else 3)
            f.seek(0)
            return f.read()

    data = write(True)
    assert data == write(False)
    points = np.frombuffer(data, dtype="<f4", count=27*count).reshape(3, -1, 3)
    assert points[0, :, 0].max() < points[1, :, 0].min()
    styles = np.frombuffer(data, dtype=np.uint8, offset=108*count).reshape(3, count, 4)
    assert np.all(styles[:, :, 3] == np.array([[4], [2], [6]]))


if __name__ == "__main__":
    main()
