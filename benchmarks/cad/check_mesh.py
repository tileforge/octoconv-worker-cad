"""Run in the model image with the verified corpus mounted at the supplied path."""
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile


def main():
    source = Path(sys.argv[1]) / "033.step"
    assert hashlib.sha256(source.read_bytes()).hexdigest() == (
        "e664cfdf7e484b1c0d187bffadefd246130770d06d46c8102cc1ced3d4318b84")
    with tempfile.TemporaryDirectory() as work, tempfile.TemporaryFile() as mesh:
        measure = Path(work) / "measure.json"
        args = ["cad-mesh", "--format", "step", "--mesh-fd", str(mesh.fileno()),
                "--measure", str(measure), "--max-triangles"]
        result = subprocess.run([*args, "100000", source], pass_fds=(mesh.fileno(),),
                                capture_output=True, text=True)
        assert result.returncode == 0, (result.stderr, result.stdout)
        verdict = json.loads(result.stdout.removeprefix("CADVERDICT "))
        doc = json.loads(measure.read_text())
        assert verdict["verdict"] == "ok" and verdict["triangles"] == doc["triangles"]
        assert mesh.seek(0, 2) == 36 * verdict["triangles"] > 0
        assert doc["volume"] > 0 and doc["closed_solids"] > 0
        mesh.truncate(0)
        limit = str(verdict["triangles"] - 1)
        result = subprocess.run([*args, limit, source], pass_fds=(mesh.fileno(),),
                                capture_output=True, text=True)
        assert result.returncode == 4 and "triangle_limit" in result.stdout, result
        assert mesh.seek(0, 2) == 0
    print("ok")


if __name__ == "__main__":
    main()
