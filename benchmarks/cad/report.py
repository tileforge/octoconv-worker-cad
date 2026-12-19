"""Validate the paired JSONL runs and emit a portable per-attempt table."""
import argparse
import csv
import json
import math
from pathlib import Path
from statistics import median

from run import records

MODES = ("technical", "realistic")
STAGES = ("guard", "mesh", "render", "judge")
COLUMNS = ["model", "mode", "status", "failed_stage", "wall_ms", "peak_kib",
           *(s + "_us" for s in STAGES), "png_bytes", "triangles", "segments", "solids",
           "measurements_sha256", "sha256", "error"]


def pair(rows, inputs):
    expected = {(model, mode) for model in inputs for mode in MODES}
    results = {}
    for row in rows:
        key = (row["model"], row["mode"])
        if key not in expected:
            raise ValueError(f"unknown result: {key}")
        if key in results:
            raise ValueError(f"duplicate result: {key}")
        if row["input_sha256"] != inputs[row["model"]]:
            raise ValueError(f"input checksum mismatch: {key}")
        if not math.isfinite(row["wall_ms"]) or row["wall_ms"] <= 0 or row["peak_kib"] <= 0:
            raise ValueError(f"missing wall time or memory: {key}")
        if not row.get("error"):
            if row["intermediate_stl"]:
                raise ValueError(f"unexpected intermediate STL: {key}")
            segments = row.get("segments", 0)
            valid = (row["triangles"] > 0 and segments == 0) or (
                row["model"].endswith(".iges") and row["triangles"] == 0 and segments > 0)
            if row["png_bytes"] <= 0 or not valid:
                raise ValueError(f"invalid output: {key}")
        results[key] = row
    if missing := expected - results.keys():
        raise ValueError(f"missing {len(missing)} results, first: {min(missing)}")
    return results


def flatten(row):
    fields = dict(row, status="error" if row.get("error") else "ok")
    for stage, value in row["stage_us"].items():
        fields[stage + "_us"] = value
    return {key: fields[key] if fields.get(key) is not None else "-" for key in COLUMNS}


def p95(values):
    return sorted(values)[math.ceil(len(values) * 0.95) - 1]


def summary(results, models):
    common = [m for m in models if all(not results[m, mode].get("error") for mode in MODES)]
    for mode in MODES:
        passed = sum(not results[m, mode].get("error") for m in models)
        rows = [results[m, mode] for m in common]
        if not rows:
            print(mode, f"{passed}/{len(models)}", "no common successes")
            continue
        times = [r["wall_ms"] for r in rows]
        peaks = [r["peak_kib"] for r in rows]
        sizes = [r["png_bytes"] for r in rows]
        print(mode, f"{passed}/{len(models)}", f"matched={len(rows)}",
              f"median={median(times)/1000:.3f}s", f"p95={p95(times)/1000:.3f}s",
              f"peakRSS_median={median(peaks)/1024:.1f}MiB",
              f"peakRSS_max={max(peaks)/1024:.1f}MiB", f"png_median={median(sizes)/1024:.1f}KiB")
    different = [m for m in common if results[m, MODES[0]]["measurements_sha256"]
                 != results[m, MODES[1]]["measurements_sha256"]]
    if different:
        print("Measurement differences:", *different)
    return different


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("logs", nargs="+", type=Path)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    manifest = records()
    models = [r["model"] for r in manifest]
    if len(set(models)) != len(models) or len({r["sha256"] for r in manifest}) != len(models):
        parser.error("duplicate input name or digest in manifest")
    rows = []
    for path in args.logs:
        with path.open() as stream:
            rows.extend(map(json.loads, stream))
    results = pair(rows, {r["model"]: r["sha256"] for r in manifest})
    with args.output.open("x", encoding="utf-8", newline="") as out:
        writer = csv.DictWriter(out, fieldnames=COLUMNS, delimiter="\t", lineterminator="\n")
        writer.writeheader()
        for model in models:
            for mode in MODES:
                writer.writerow(flatten(results[model, mode]))
    print("ALL")
    different = summary(results, models)
    for fmt in ("step", "stl", "iges"):
        print(fmt.upper())
        summary(results, [m for m in models if m.endswith("." + fmt)])
    large = [r for r in manifest if r["model"].endswith(".step") and int(r["bytes"]) >= 5_000_000]
    print("STEP >= 5 MB")
    summary(results, [r["model"] for r in large])
    print("STEP >= 5 MB, at least 10 assembly references")
    summary(results, [r["model"] for r in large if int(r["nauo"]) >= 10])
    if different:
        raise SystemExit("inspect mismatched measurements in the table")


if __name__ == "__main__":
    main()
