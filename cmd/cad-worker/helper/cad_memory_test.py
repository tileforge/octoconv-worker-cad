"""Integration checks with the model image's Open CASCADE and VTK."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

import numpy as np
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Writer
from OCP.gp import gp_Pnt

HELPERS = Path(__file__).parent


def helper(name, *args, fd):
    cmd = [name] if name == "cad-stl" else [sys.executable, "-IB", str(HELPERS / name)]
    result = subprocess.run(
        [*cmd, *map(str, args)],
        pass_fds=(fd,), capture_output=True, text=True)
    assert result.returncode == 0, (result.stderr, result.stdout)
    return json.loads(result.stdout.split("CADVERDICT ")[-1])


def main():
    with tempfile.TemporaryDirectory() as tmp:
        job = Path(tmp)
        step = job / "box.step"
        writer = STEPControl_Writer()
        writer.Transfer(BRepPrimAPI_MakeBox(gp_Pnt(1, -3, 5), 10, 20, 30).Shape(), STEPControl_AsIs)
        assert writer.Write(str(step)) == IFSelect_RetDone
        stl = job / "explicit.stl"
        with tempfile.TemporaryFile() as mesh:
            fd = mesh.fileno()
            helper("cad-mesh", "--format", "step", step, stl, fd=fd)
            assert stl.stat().st_size == 84 + 50 * 12
            for src, engine, args in [(step, "cad-mesh", ["--format", "step"]), (stl, "cad-stl", [])]:
                mesh.seek(0)
                mesh.truncate()
                measurement = job / f"{engine}.json"
                args.extend(["--measure", measurement, "--mesh-fd", fd, "--max-triangles", 12])
                if engine == "cad-stl":
                    args.extend(["--max-bytes", stl.stat().st_size])
                verdict = helper(engine, *args, src, fd=fd)
                draft = json.loads(measurement.read_bytes())
                assert np.isclose(draft["volume"], 6000) and np.isclose(draft["area"], 2200)
                assert verdict["triangles"] == 12
                assert not (job / "mesh.stl").exists()
                payload = os.pread(fd, 1000, 0)
                assert len(payload) == 12 * 9 * 4
                points = np.frombuffer(payload, dtype="<f4").reshape(-1, 3)
                assert np.array_equal(points.min(axis=0), [1, -3, 5])
                assert np.array_equal(points.max(axis=0), [11, 17, 35])
                a, b, c = points.reshape(-1, 3, 3).transpose(1, 0, 2)
                assert np.isclose(np.sum(np.cross(a, b) * c) / 6, 6000)
                png = job / "out.png"
                frame = helper("cad-render", "--mesh-fd", fd, "--size", 256, png, fd=fd)
                assert frame["triangles"] == 12
                assert png.read_bytes().startswith(b"\x89PNG")
            limited = subprocess.run([sys.executable, "-IB", str(HELPERS / "cad-mesh"),
                                      "--format", "step", "--mesh-fd", str(fd), "--max-triangles", "11",
                                      str(step)], pass_fds=(fd,), capture_output=True)
            assert limited.returncode != 0 and b"too_complex" in limited.stdout
            broken = job / "overflow.stl"
            broken.write_text("solid part\nfacet normal 0 0 1\nouter loop\n"
                              "vertex 1e40 0 0\nvertex 0 1 0\nvertex 1 0 0\n"
                              "endloop\nendfacet\nendsolid part\n")
            for source, code, reason in [(stl, 4, b"triangle_limit"), (broken, 2, b"stl_malformed")]:
                mesh.seek(0)
                mesh.truncate()
                draft = job / "rejected.json"
                invalid = subprocess.run(["cad-stl", "--measure", str(draft), "--mesh-fd", str(fd),
                                          "--max-triangles", "11", "--max-bytes", "1024", str(source)],
                                         pass_fds=(fd,), capture_output=True)
                assert invalid.returncode == code and reason in invalid.stdout, invalid
                assert not draft.exists() and os.fstat(fd).st_size == 0
    print("ok")


if __name__ == "__main__":
    main()
