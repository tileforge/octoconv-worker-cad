"""Pair two cadbench JSONL logs by input digest and mode, retaining every failure."""
import argparse
import csv
import json
import math
from pathlib import Path
from statistics import median
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from report import MODES, pair, p95
from run import records

MM = {"mm": 1.0, "inch": 25.4, "cm": 10.0, "m": 1000.0, "foot": 304.8, "micrometre": 0.001}


def load(path, inputs):
    with path.open(encoding="utf-8") as file:
        return pair(map(json.loads, file), inputs)


def code(row):
    if not row.get("error"):
        return "ok"
    error = row["error"]
    if "deadline exceeded" in error:
        return "timeout"
    if "signal:" in error:
        return "signal"
    return error.split(": ")[-1].split()[0][:64]


def geometry(a, b):
    """Screen for gross mismatches. Passing is not a proof of geometric equivalence."""
    if a.get("error") or b.get("error"):
        if a.get("error") and b.get("error"):
            return "neither", None, None
        return ("rust_only" if a.get("error") else "stock_only"), None, None
    if a["unit"] not in MM or b["unit"] not in MM:
        return "unverified_unit", None, None
    scale_a, scale_b = MM[a["unit"]], MM[b["unit"]]
    bounds = a["bbox"]
    span = max(hi - lo for lo, hi in zip(bounds["min"], bounds["max"])) * scale_a
    delta = max(abs(x * scale_a - y * scale_b) for key in ("min", "max")
                for x, y in zip(bounds[key], b["bbox"][key]))
    flags = []
    if delta > max(0.01, 0.002 * span):
        flags.append("bounds")
    if a["solids"] != b["solids"]:
        flags.append("solids")
    vol_pct = None
    if a["volume"] is not None and b["volume"] is not None:
        vol_pct = abs(b["volume"] * scale_b**3 / (a["volume"] * scale_a**3) - 1) * 100
        if not math.isfinite(vol_pct) or vol_pct > 1:
            flags.append("volume")
    elif a["volume"] != b["volume"]:
        flags.append("volume_presence")
    return "+".join(flags) or ("matched" if vol_pct is not None else "no_volume"), delta, vol_pct


def comparison(a, b):
    label, delta, vol_pct = geometry(a, b)
    fields = dict(model=a["model"], mode=a["mode"], comparison=label)
    for prefix, row in [("stock", a), ("rust", b)]:
        fields[prefix + "_status"] = code(row)
        fields[prefix + "_ms"] = row["wall_ms"]
        for stage in ("mesh", "render"):
            fields[f"{prefix}_{stage}_us"] = row["stage_us"].get(stage)
        for key in ("peak_kib", "triangles", "solids", "unit", "volume", "png_bytes"):
            fields[f"{prefix}_{key}"] = row.get(key)
    fields["max_bound_delta_mm"] = delta
    fields["volume_delta_pct"] = vol_pct
    fields["same_png"] = int(a["sha256"] == b["sha256"]) if "sha256" in a and "sha256" in b else None
    # Append columns to preserve the positions in historical TSV reports.
    for prefix, row in [("stock", a), ("rust", b)]:
        fields[prefix + "_segments"] = None if row.get("error") else row.get("segments", 0)
    return fields


def print_summary(rows):
    for fmt in ("step", "stl", "iges", "all"):
        for mode in MODES:
            subset = [r for r in rows if r["mode"] == mode and (fmt == "all" or r["model"].endswith("." + fmt))]
            common = [r for r in subset if r["stock_status"] == r["rust_status"] == "ok"]
            print(fmt, mode, f"common={len(common)}/{len(subset)}")
            for backend in ("stock", "rust"):
                times = [r[backend + "_ms"] for r in common]
                successes = sum(r[backend + "_status"] == "ok" for r in subset)
                if times:
                    print(f"  {backend}: {successes} OK, matched median {median(times):.1f} ms, "
                          f"P95 {p95(times):.1f} ms, mesh median "
                          f"{median(r[backend + '_mesh_us'] for r in common) / 1000:.1f} ms")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("stock", type=Path)
    parser.add_argument("rust", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    inputs = {record["model"]: record["sha256"] for record in records()}
    baseline = load(args.stock, inputs)
    candidate = load(args.rust, inputs)
    rows = [comparison(baseline[m, mode], candidate[m, mode]) for m in inputs for mode in MODES]
    with args.output.open("x", encoding="utf-8", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=rows[0].keys(), delimiter="\t", lineterminator="\n")
        writer.writeheader()
        for row in rows:
            writer.writerow({k: v if v is not None else "-" for k, v in row.items()})
    print_summary(rows)


if __name__ == "__main__":
    main()
