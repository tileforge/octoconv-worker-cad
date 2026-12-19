"""Measure both modes in a warmed Linux CAD worker. See README.md."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import select
import shutil
import subprocess
import tempfile

from run import corpus, rss_kib

PNG_HEADER = b"\x89PNG\r\n\x1a\n"


def response(proc):
    line = proc.stdout.readline()
    if not line:
        raise RuntimeError(f"cadbench stopped unexpectedly (status {proc.poll()})")
    return json.loads(line)


def render(proc, source, mode, keep, default_view=False):
    with tempfile.TemporaryDirectory() as work:
        src = Path(work) / source.name
        shutil.copyfile(source, src)
        with src.open("rb") as stream:
            input_sha256 = hashlib.file_digest(stream, "sha256").hexdigest()
        dst = Path(work) / "preview.png"
        options = dict(size=1280, render_mode=mode, dimensions=True, assume_unit="mm")
        if not default_view:
            options["view"] = "iso"
        request = dict(input=str(src), output=str(dst), options=options)
        proc.stdin.write(json.dumps(request) + "\n")
        proc.stdin.flush()
        peak = rss_kib(proc.pid)
        while not select.select([proc.stdout], [], [], 0.01)[0]:
            peak = max(peak, rss_kib(proc.pid))
        row = response(proc)
        row.update(model=source.name, mode=mode, peak_kib=peak, input_sha256=input_sha256)
        if "error" in row:
            return row
        try:
            image = dst.read_bytes()
            if not image.startswith(PNG_HEADER):
                raise ValueError("invalid PNG")
            body = Path(str(dst) + ".measurements.json").read_bytes()
            meta = json.loads(body)
            draft = json.loads((Path(work) / "measure.json").read_bytes())
            row.update(png_bytes=len(image), sha256=hashlib.sha256(image).hexdigest(),
                       measurements_sha256=hashlib.sha256(body).hexdigest(),
                       bbox=meta["bbox"], volume=meta["volume"], solids=meta.get("solids"),
                       unit=meta["unit"], area=meta.get("area"), closed_solids=meta.get("closed_solids"),
                       triangles=draft["triangles"], segments=draft.get("segments", 0),
                       intermediate_stl=(Path(work) / "mesh.stl").exists())
        except (OSError, ValueError, KeyError, TypeError) as exc:
            row.update(error=str(exc), failed_stage="output")
            return row
        if keep:
            (keep / f"{source.name}.{mode}.png").write_bytes(image)
            (keep / f"{source.name}.{mode}.json").write_bytes(body)
        return row


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("models", type=Path)
    parser.add_argument("--tool", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--keep", type=Path, help="directory for successful images and measurements")
    parser.add_argument("--start", type=int, default=1, help="first row of the manifest, one-based")
    parser.add_argument("--count", type=int)
    parser.add_argument("--default-view", action="store_true",
                        help="leave the camera unpinned to exercise worker recovery")
    args = parser.parse_args()
    files = list(corpus(args.models, False, args.start, args.count))
    if args.keep:
        args.keep.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory() as home, args.output.open("x") as output:
        env = dict(os.environ, HOME=home, XDG_CACHE_HOME=home + "/.cache")
        with subprocess.Popen([args.tool.resolve(), "--batch"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              text=True, start_new_session=True, env=env) as proc:
            try:
                if response(proc) != {"ready": True}:
                    raise RuntimeError("cadbench preflight failed")
                for i, source in enumerate(files, args.start):
                    modes = ("technical", "realistic")
                    for mode in modes if i % 2 else reversed(modes):
                        row = render(proc, source, mode, args.keep, args.default_view)
                        output.write(json.dumps(row) + "\n")
                        output.flush()
            finally:
                proc.stdin.close()
            if proc.wait() != 0:
                raise RuntimeError(f"cadbench exited with status {proc.returncode}")


if __name__ == "__main__":
    main()
