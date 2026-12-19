"""Integration checks in the candidate image, outside the timed runs."""
import json
import os
from pathlib import Path
import runpy
import tempfile
from unittest.mock import patch


def single_thread():
    tasks = os.listdir("/proc/self/task")
    if tasks != [str(os.getpid())]:
        raise RuntimeError(f"unexpected threads at process boundary: {tasks}")


def main():
    # Load the same entry point and symbol order used for STEP jobs.
    helper = runpy.run_path("/usr/local/bin/cad-mesh")
    stock = helper["stock_mesh"]
    grid = helper["load_grid"]()
    stock.preview_step_transfer = helper["transfer_scope"](grid, stock.preview_step_transfer)
    from OCP.Interface import Interface_Static
    from OCP.STEPControl import STEPControl_Reader

    source = Path("/models/108.step")
    tools = runpy.run_path("/opt/experiment/run.py")
    ref = tools["references"](Path("/opt/experiment/step-first-preview.tsv"))[source.name]
    if tools["digest"](source) != ref["input_sha256"]:
        raise ValueError("unexpected fixture")
    if stock.assembly_workers(7) < 7:
        raise RuntimeError("the fork check requires at least seven CPUs in the affinity mask")

    # Raise after a real parallel transfer to exercise the exceptional exit.
    reader = STEPControl_Reader()
    assert Interface_Static.SetCVal_s("xstep.cascade.unit", "MM")
    reader.ReadFile(str(source))

    class Interrupted(Exception):
        pass

    try:
        with stock.preview_step_transfer(True):
            assert reader.TransferRoots() == 1
            assert grid.parallel_grids() > 0
            raise Interrupted()
    except Interrupted:
        pass
    single_thread()
    assert grid.end_transfer() == -1

    # Run the actual mesh path and check every measurement fork.
    attempts = []
    fork = os.fork

    def checked_fork():
        single_thread()
        attempts.append(os.getpid())
        return fork()

    with tempfile.TemporaryDirectory() as tmp, tempfile.TemporaryFile() as mesh, \
            tempfile.TemporaryFile() as verdict, patch.dict(os.environ, TMPDIR=tmp), \
            patch.object(os, "fork", checked_fork):
        draft = Path(tmp) / "measure.json"
        status = stock.run("step", str(source), None, verdict.fileno(), "standard",
                           str(draft), mesh.fileno(), 3835382)
        assert status == 0 and len(attempts) == stock.MEASURE_WORKERS
        assert json.loads(draft.read_text())["triangles"] == int(ref["triangles"])
        stats = json.loads((Path(tmp) / "grid.json").read_text())
        assert stats["parallel_grids"] > 0
        assert os.fstat(mesh.fileno()).st_size == 36 * int(ref["triangles"])
    print(f"clean exception exit and {len(attempts)} single-threaded forks")


if __name__ == "__main__":
    main()
