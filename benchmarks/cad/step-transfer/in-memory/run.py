"""Time one pass through the real preflighted converter, with a fresh STEP import per job."""
import argparse
import csv
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
MODELS = ("108.step", "111.step", "103.step", "104.step", "115.step", "114.step")
DIGESTS = ("png_sha256", "measurements_sha256", "input_sha256")
COLUMNS = ("pass", "variant", "model", "wall_ms", "guard_us", "mesh_us", "render_us",
           "judge_us", "threads", "grids", "parallel_grids", "solids", "triangles", *DIGESTS)


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def references(path):
    with path.open() as f:
        return {r["model"]: r for r in csv.DictReader(f, delimiter="\t") if r["version"] == "overlap"}


def verify(row, ref):
    for key in (*DIGESTS, "solids", "triangles"):
        if str(row[key]) != ref[key]:
            raise ValueError(f"{row['model']} changed {key}")
    threads, grids, parallel = (int(row[k]) for k in ("threads", "grids", "parallel_grids"))
    if row["variant"] == "stock":
        if (threads, grids, parallel) != (0, 0, 0):
            raise ValueError("unexpected grid instrumentation on stock")
    else:
        if not (1 <= threads <= 4 and 0 <= parallel <= grids):
            raise ValueError("invalid projection counters")
        if row["model"] in ("108.step", "111.step") and not parallel:
            raise ValueError("the parallel implementation was not exercised")


def preview(proc, directory, name, variant, ref):
    src = directory / name
    out = directory / "result.png"
    shutil.copyfile(Path("/models") / name, src)
    input_sha = digest(src)
    if input_sha != ref["input_sha256"]:
        raise ValueError(f"unexpected fixture {name}")
    request = dict(input=str(src), output=str(out), options=dict(
        size=1280, dimensions=True, render_mode="realistic", assume_unit="mm"))
    print(json.dumps(request), file=proc.stdin, flush=True)
    result = json.loads(proc.stdout.readline())
    if "error" in result:
        raise RuntimeError(f"{name}: {result['error']}")
    measure = Path(str(out) + ".measurements.json")
    draft = json.loads((directory / "measure.json").read_text())
    stats = directory / "grid.json"
    if stats.exists() != (variant == "parallel"):
        raise ValueError("wrong image or missing projection counters")
    counters = json.loads(stats.read_text()) if stats.exists() else {}
    row = dict(model=name, variant=variant, wall_ms=result["wall_ms"], input_sha256=input_sha,
               png_sha256=digest(out), measurements_sha256=digest(measure),
               solids=draft["solids"], triangles=draft["triangles"])
    for stage in ("guard", "mesh", "render", "judge"):
        row[stage + "_us"] = result["stage_us"][stage]
    for key in ("threads", "grids", "parallel_grids"):
        row[key] = counters.get(key, 0)
    verify(row, ref)
    return row


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("variant", choices=("stock", "parallel"))
    ap.add_argument("number", type=int, choices=(1, 2, 3))
    args = ap.parse_args()
    ref = references(HERE / "step-first-preview.tsv")
    env = dict(os.environ, CAD_STEP_CACHE_MAX_ENTRIES="0", TMPDIR="/tmp")
    writer = csv.DictWriter(sys.stdout, fieldnames=COLUMNS, delimiter="\t", lineterminator="\n")
    with subprocess.Popen(["cadbench", "--batch"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          env=env, text=True) as proc:
        if json.loads(proc.stdout.readline()) != {"ready": True}:
            raise RuntimeError("CAD preflight failed")
        if args.number == 1 and args.variant == "stock":
            writer.writeheader()
        for name in (MODELS[::-1] if args.number == 2 else MODELS):
            with tempfile.TemporaryDirectory(dir="/tmp") as tmp:
                row = preview(proc, Path(tmp), name, args.variant, ref[name])
                row["pass"] = args.number
                writer.writerow(row)
                sys.stdout.flush()
        proc.stdin.close()
        if proc.wait(timeout=10):
            raise RuntimeError("cadbench failed")


if __name__ == "__main__":
    main()
