"""Run inside the single-threaded Linux model image before loading NumPy."""
from importlib.machinery import SourceFileLoader
import os
from pathlib import Path
from unittest.mock import patch

from OCP.BRep import BRep_Builder
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.OSD import OSD_ThreadPool, OSD_Parallel
from OCP.TopoDS import TopoDS_Compound
from OCP.gp import gp_Pnt

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def assembly(count):
    b = BRep_Builder()
    shape = TopoDS_Compound()
    b.MakeCompound(shape)
    for i in range(count):
        b.Add(shape, BRepPrimAPI_MakeBox(gp_Pnt(2*i, 0, 0), 1, 2, 3).Shape())
    return shape


def main():
    many = assembly(86)
    with patch.object(os, "sched_getaffinity", return_value={0}):
        assert mesh.step_mesh_workers(many) == 1
    with patch.object(os, "sched_getaffinity", side_effect=OSError):
        assert mesh.step_mesh_workers(many) == 1
    with patch.object(os, "sched_getaffinity", return_value=set(range(12))):
        assert mesh.step_mesh_workers(assembly(85)) == 1
        assert mesh.step_mesh_workers(many) == (4 if OSD_Parallel.ToUseOcctThreads_s() else 1)
    if not OSD_Parallel.ToUseOcctThreads_s():
        return

    pool = OSD_ThreadPool.DefaultPool_s()
    pool.Init(4)
    pool.SetNbDefaultThreadsToLaunch(3)
    with patch("OCP.BRepMesh.BRepMesh_IncrementalMesh", side_effect=RuntimeError("interrupted")):
        try:
            mesh.mesh_shape(many, 0.01, 0.35, 2)
        except RuntimeError as exc:
            assert str(exc) == "interrupted"
        else:
            raise AssertionError("meshing error was swallowed")
    assert (pool.NbThreads(), pool.NbDefaultThreadsToLaunch()) == (4, 3)
    for n in (1, 4, 2):
        shape = assembly(86)
        work = mesh.mesh_shape(shape, 0.01, 0.35, n)
        assert work.IsDone() and not work.GetStatusFlags() & mesh.mesh_failure_mask()
        assert mesh.face_survey(shape) == (516, 516, 1032)
        assert (pool.NbThreads(), pool.NbDefaultThreadsToLaunch()) == (4, 3)
        assert len(os.listdir("/proc/self/task")) == 1
        assert mesh.solid_summary(shape, parallel=True) == mesh.solid_summary(shape)


if __name__ == "__main__":
    main()
