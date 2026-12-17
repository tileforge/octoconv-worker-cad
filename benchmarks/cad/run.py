"""Fetch the pinned sample or time fresh worker processes in a Linux model image."""
import argparse
import csv
import hashlib
from http.client import IncompleteRead
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.parse import quote
from urllib.request import urlopen


SOURCES = {
    "freecad": "FreeCAD/FreeCAD-library/544a254e090eaf7bfbb6a9b69e249dc0d3d29d67",
    "occt": "a-betenev/opencascade-dataset/d78a7a9e6de57699261fa03641ec1b5bafac39a1",
}


def records():
    with Path(__file__).with_name("models.tsv").open(encoding="utf-8") as manifest:
        return list(csv.DictReader(manifest, delimiter="\t"))


def download_verified(record, path, size):
    source = SOURCES[record["source"]]
    url = f"https://raw.githubusercontent.com/{source}/{quote(record['path'])}"
    # Failed or truncated transfers never enter the corpus. Large assemblies
    # can take minutes to download on a slow connection.
    for attempt in range(3):
        try:
            with urlopen(url, timeout=180) as response:
                data = response.read(size + 1)
        except (URLError, TimeoutError, IncompleteRead, ConnectionError) as exc:
            if attempt == 2 or (isinstance(exc, HTTPError) and exc.code < 500):
                raise
        else:
            if len(data) == size:
                if hashlib.sha256(data).hexdigest() != record["sha256"]:
                    raise ValueError(f"{path.name}: download checksum mismatch")
                path.write_bytes(data)
                return
            if attempt == 2:
                raise ValueError(f"{path.name}: unexpected download size")
        time.sleep(2**attempt)


def corpus(directory, download, start=1, count=None):
    rows = records()[start - 1:][:count]
    if start < 1 or not rows or (count is not None and (count < 1 or count != len(rows))):
        raise ValueError("range outside the manifest")
    for record in rows:
        name = record["model"]
        if not re.fullmatch(r"[0-9]{3}\.(step|stl|iges)", name):
            raise ValueError(f"invalid model name: {name}")
        path = directory / name
        size = int(record["bytes"])
        if not 0 < size <= 64 * 1024 * 1024:
            raise ValueError(f"{name}: invalid file size")
        if download and not path.exists():
            download_verified(record, path, size)
        else:
            with path.open("rb") as stream:
                if path.stat().st_size != size or hashlib.file_digest(stream, "sha256").hexdigest() != record["sha256"]:
                    raise ValueError(f"{name}: file checksum mismatch")
        yield path


def rss_kib(session):
    # The sandbox puts each helper in its own process group in the same session.
    total = 0
    for proc in Path("/proc").iterdir():
        if not proc.name.isdigit():
            continue
        try:
            if os.getsid(int(proc.name)) == session:
                for line in (proc / "status").read_text().splitlines():
                    if line.startswith("VmRSS:"):
                        total += int(line.split()[1])
                        break
        except (ProcessLookupError, FileNotFoundError, PermissionError):
            continue
    return total


def render(tool, source, mode):
    with tempfile.TemporaryDirectory() as work:
        src = Path(work) / source.name
        shutil.copyfile(source, src)
        dst = Path(work) / "preview.png"
        opts = json.dumps(dict(size=1280, render_mode=mode, dimensions=True, view="iso", assume_unit="mm"))
        env = dict(os.environ, HOME=work, XDG_CACHE_HOME=work + "/.cache", TMPDIR=work)
        peak = 0
        with tempfile.TemporaryFile() as logs:
            start = time.monotonic()
            with subprocess.Popen([tool, src, dst, opts], cwd=work, env=env, start_new_session=True,
                                  stdout=logs, stderr=logs) as proc:
                while proc.poll() is None:
                    peak = max(peak, rss_kib(proc.pid))
                    try:
                        proc.wait(timeout=0.005)
                    except subprocess.TimeoutExpired:
                        continue
            elapsed = time.monotonic() - start
            result = dict(wall_ms=round(elapsed * 1000, 2), peak_kib=peak)
            if proc.returncode:
                logs.seek(0)
                return dict(result, error=logs.read(512).decode(errors="replace").strip())
        try:
            data = dst.read_bytes()
            meta = json.loads(Path(str(dst) + ".measurements.json").read_text())
            if not data.startswith(b"\x89PNG\r\n\x1a\n"):
                return dict(result, error="invalid PNG")
            result.update(png_bytes=len(data), sha256=hashlib.sha256(data).hexdigest(),
                          bbox=meta["bbox"], volume=meta["volume"],
                          intermediate_stl=(Path(work) / "mesh.stl").exists())
            return result
        except (OSError, ValueError, KeyError, TypeError) as exc:
            return dict(result, error=str(exc))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("models", type=Path)
    parser.add_argument("--fetch", action="store_true", help="download and verify the corpus only")
    parser.add_argument("--tool", type=Path)
    parser.add_argument("--start", type=int, default=1)
    parser.add_argument("--count", type=int)
    parser.add_argument("--output", type=Path)
    parser.add_argument("--mode", default="realistic", choices=["technical", "realistic"])
    args = parser.parse_args()
    if args.fetch:
        args.models.mkdir(parents=True, exist_ok=True)
    elif not args.tool or not args.output:
        parser.error("measurement requires --tool and --output")
    files = list(corpus(args.models, args.fetch, args.start, args.count))
    if args.fetch:
        print(f"Verified {len(files)} inputs")
        return
    tool = args.tool.resolve()
    warmup = render(tool, files[0], args.mode)
    if "error" in warmup:
        raise RuntimeError(warmup["error"])
    with args.output.open("x") as output:
        for source in files:
            row = render(tool, source, args.mode)
            row.update(model=source.name, mode=args.mode)
            output.write(json.dumps(row) + "\n")
            output.flush()


if __name__ == "__main__":
    main()
