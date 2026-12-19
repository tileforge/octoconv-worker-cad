"""Run in the Linux model image with OPENBLAS_NUM_THREADS=1."""
import json
import os
import tempfile
from importlib.machinery import SourceFileLoader
from pathlib import Path
from unittest.mock import Mock, patch

from OCP.BRep import BRep_Builder
from OCP.BRepBuilderAPI import BRepBuilderAPI_MakeVertex
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Writer
from OCP.TopoDS import TopoDS_Compound
from OCP.gp import gp_Pnt

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def assembly(count):
    b = BRep_Builder()
    shape = TopoDS_Compound()
    b.MakeCompound(shape)
    for i in range(count):
        b.Add(shape, BRepPrimAPI_MakeBox(gp_Pnt(10*i, 0, 0), 1+i/100, 2, 3).Shape())
    return shape


def check_jobs():
    shape = assembly(19)
    with patch.object(os, "sched_getaffinity", return_value=set(range(4))):
        assert mesh.overlap_plan(shape, 4) is None
    for cpus, expected in ((5, (3, 2)), (6, (4, 2)), (7, (4, 3)), (16, (4, 3))):
        with patch.object(os, "sched_getaffinity", return_value=set(range(cpus))):
            batch, readers, threads = mesh.overlap_plan(shape, 4)
            assert len(batch) == 19
            assert (readers, threads) == expected
            assert readers + threads <= cpus
    with patch.object(os, "sched_getaffinity", return_value=set(range(7))):
        assert mesh.overlap_plan(assembly(15), 4) is None
        assert mesh.overlap_plan(shape, 1) is None
        with patch.object(mesh, "ASSEMBLY_BATCH", 18):
            assert mesh.overlap_plan(shape, 4) is None

    BRep_Builder().Add(shape, BRepBuilderAPI_MakeVertex(gp_Pnt(999, 0, 0)).Vertex())
    assert mesh.has_loose_geometry(shape)
    solids = list(mesh.solid_occurrences(shape))
    expected = [mesh.measure_solid(s) for s in solids]
    for workers in (1, 4):
        with mesh.measuring_solids(solids, workers, background=True, bounds_shape=shape) as finish:
            rows, bounds = finish()
        assert rows == expected and bounds == mesh.document_box(shape)
        assert bounds[1][0] >= 999
    with patch.object(os, "fork", side_effect=OSError):
        # When no child starts, the parent consumes the same priority queue.
        # Equal weights must retain their relative order.
        with patch.object(mesh, "shape_count", side_effect=[1, 3, 3, 2]), \
             patch.object(mesh, "measure_solid", wraps=mesh.measure_solid) as calls:
            with mesh.measuring_solids(solids[:4], 4, background=True) as finish:
                assert finish() == (expected[:4], None)
            assert [c.args[0] for c in calls.call_args_list] == [solids[i] for i in (1, 2, 3, 0)]

    parent = os.getpid()

    def missing(_):
        assert os.getpid() != parent
        os._exit(0)

    with patch.object(mesh, "measure_solid", side_effect=missing):
        with mesh.measuring_solids(solids, 1, background=True) as finish:
            try:
                finish()
            except ValueError as exc:
                assert "missing assembly measurement" in str(exc)
            else:
                raise AssertionError("missing slot accepted")


def check_run():
    with tempfile.TemporaryDirectory() as tmp:
        src = str(Path(tmp) / "assembly.step")
        writer = STEPControl_Writer()
        assert writer.Transfer(assembly(86), STEPControl_AsIs) == IFSelect_RetDone
        assert writer.Write(src) == IFSelect_RetDone

        def render(cpus, limit=2000):
            draft = Path(tmp) / f"draft-{cpus}-{limit}.json"
            with tempfile.TemporaryFile() as f, tempfile.TemporaryFile() as verdict:
                with patch.object(os, "sched_getaffinity", return_value=set(range(cpus))):
                    status = mesh.run("step", src, None, verdict.fileno(), "standard", str(draft), f.fileno(), limit)
                verdict.seek(0)
                result = json.loads(verdict.read().split(b"CADVERDICT ")[-1])
                f.seek(0)
                return status, result, draft.read_bytes() if draft.exists() else None, f.read()

        serial = render(1)
        assert serial[0] == 0 and serial[1]["triangles"] == 1032
        for cpus, readers, threads in ((5, 3, 2), (6, 4, 2), (7, 4, 3)):
            with patch.object(mesh, "measure_solid", wraps=mesh.measure_solid) as measured, \
                 patch.object(mesh, "measuring_solids", wraps=mesh.measuring_solids) as jobs, \
                 patch.object(mesh, "mesh_shape", wraps=mesh.mesh_shape) as build:
                assert render(cpus) == serial
                assert measured.call_count == 0  # All 86 occurrences were measured in children.
                assert jobs.call_args.args[1] == readers and jobs.call_args.kwargs["background"]
                assert build.call_args.args[-1] == threads
        # Any status from the first pass discards the speculative result.
        # Force a real second pass and verify that it gets fresh measurements.
        from OCP.IMeshData import IMeshData_Status

        calls = []
        triangulate = mesh.mesh_shape

        def incomplete_once(shape, linear, angular, workers):
            calls.append(workers)
            if len(calls) == 1:
                return Mock(IsDone=lambda: True,
                            GetStatusFlags=lambda: IMeshData_Status.IMeshData_Failure.value)
            return triangulate(shape, linear, angular, workers)

        survey = mesh.face_survey
        with patch.object(mesh, "mesh_shape", side_effect=incomplete_once), \
             patch.object(mesh, "face_survey", side_effect=lambda shape: (516, 515, 1030)
                          if len(calls) == 1 else survey(shape)), \
             patch.object(mesh, "parallel_measurements", wraps=mesh.parallel_measurements) as after:
            assert render(7, 2002) == serial
            assert calls == [3, 4] and after.call_count == 1

        status, result, draft, data = render(7, 1031)
        assert status == mesh.EXIT_TOO_COMPLEX and result["reason"] == "triangle_limit"
        assert draft is None and not data
        try:
            os.waitpid(-1, os.WNOHANG)
        except ChildProcessError:
            pass
        else:
            raise AssertionError("unreaped measurement process")
        with patch.object(mesh, "measure_solid", side_effect=RuntimeError("bad geometry")):
            status, result, draft, _ = render(7, 2001)
            assert status == mesh.EXIT_UNREADABLE and result["reason"] == "measure_failed"
            assert draft is None


if __name__ == "__main__":
    check_jobs()
    check_run()
