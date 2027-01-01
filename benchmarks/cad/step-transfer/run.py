"""Compare the stock transfer and two thread budgets in fresh processes."""
import csv
import hashlib
from pathlib import Path
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
MODELS = ("108.step", "111.step", "103.step", "104.step", "115.step", "114.step")
VARIANTS = (("stock", "stock", 1), ("serial", "grid", 1), ("parallel", "grid", 4))
METRICS = ("read_us", "transfer_us", "roots", "solids", "faces", "grids", "parallel_grids")


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def inputs(folder):
    with (HERE / "models.tsv").open() as stream:
        manifest = {r["model"]: r for r in csv.DictReader(stream, delimiter="\t")}
    for name in MODELS:
        path = folder / name
        if digest(path) != manifest[name]["sha256"]:
            raise ValueError(f"unexpected input {name}")
    return manifest


def measure(exe, threads, path, output):
    result = subprocess.run(
        [HERE / exe, str(threads), path, output], check=True, timeout=120,
        text=True, stdout=subprocess.PIPE,
    )
    line, = (line for line in result.stdout.splitlines() if line.startswith("RESULT "))
    metrics = dict(zip(METRICS, map(int, line.split()[1:]), strict=True))
    if not output.stat().st_size or min(metrics[k] for k in ("roots", "solids", "faces")) < 1:
        raise ValueError(f"empty transfer for {path.name}")
    return metrics


def verify(name, variant, metrics, brep, reference):
    if brep != reference:
        raise ValueError(f"changed B-rep for {name} ({variant})")
    if variant != "parallel" and metrics["parallel_grids"]:
        raise ValueError(f"unexpected parallel grid for {name} ({variant})")
    # Some linkers can silently keep using the wheel's implementation.
    if name in ("108.step", "111.step"):
        if variant == "serial" and not metrics["grids"]:
            raise ValueError("the serial control did not exercise the compiled grid")
        if variant == "parallel" and not metrics["parallel_grids"]:
            raise ValueError("the parallel experiment did not exercise the compiled grid")


def main():
    folder = Path("/models")
    manifest = inputs(folder)
    with tempfile.TemporaryDirectory() as tmp:
        writer = csv.writer(sys.stdout, delimiter="\t", lineterminator="\n")
        writer.writerow(("run", "variant", "model", *METRICS, "input_sha256", "brep_sha256"))
        for i in range(3):
            # Each variant runs first once. Reverse the middle pass.
            names = MODELS[::-1] if i == 1 else MODELS
            for variant, exe, threads in VARIANTS[i:] + VARIANTS[:i]:
                for name in names:
                    path = folder / name
                    output = Path(tmp) / "out.brep"
                    metrics = measure(exe, threads, path, output)
                    reference = Path(tmp) / name
                    if i == 0 and variant == "stock":
                        output.rename(reference)
                        output = reference
                    with output.open("rb") as new, reference.open("rb") as old:
                        verify(name, variant, metrics, new.read(), old.read())
                    writer.writerow((i + 1, variant, name, *metrics.values(),
                                     manifest[name]["sha256"], digest(output)))
                    sys.stdout.flush()
                    if output != reference:
                        output.unlink()


if __name__ == "__main__":
    main()
