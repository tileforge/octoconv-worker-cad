#!/opt/venv/bin/python -IB
"""Experimental cad-mesh entry point. Keep OCCT's shape in this process."""
from contextlib import contextmanager
import ctypes
import json
import os
from pathlib import Path
import sys
import time

import stock_mesh


def load_grid():
    # OCCT resolves the grid implementation when the bindings first load.
    grid = ctypes.CDLL("/opt/venv/lib/step_grid.so", mode=ctypes.RTLD_GLOBAL)
    grid.begin_transfer.argtypes = [ctypes.c_int]
    for f in (grid.end_transfer, grid.grid_calls, grid.parallel_grids):
        f.argtypes = []
    return grid


def transfer_scope(grid, original):
    @contextmanager
    def transfer(enabled):
        with original(enabled):
            if not enabled:
                yield
                return
            threads = stock_mesh.assembly_workers(4)
            start = time.monotonic_ns()
            if grid.begin_transfer(threads):
                raise RuntimeError("cannot start OCCT grid pool")
            try:
                yield
            finally:
                if grid.end_transfer():
                    raise RuntimeError("cannot stop OCCT grid pool")
            elapsed = (time.monotonic_ns() - start) // 1000
            stats = dict(threads=threads, transfer_us=elapsed, grids=grid.grid_calls(),
                         parallel_grids=grid.parallel_grids())
            with (Path(os.environ["TMPDIR"]) / "grid.json").open("x") as f:
                json.dump(stats, f)

    return transfer


if __name__ == "__main__":
    if "--mesh-fd" in sys.argv and "--format" in sys.argv and "step" in sys.argv:
        stock_mesh.preview_step_transfer = transfer_scope(load_grid(), stock_mesh.preview_step_transfer)
    sys.exit(stock_mesh.main())
