"""Offline checks for the in-memory worker benchmark."""
import csv
import itertools
from pathlib import Path
import runpy
import unittest

HERE = Path(__file__).resolve().parent
bench = runpy.run_path(str(HERE / "run.py"))
REF = bench["references"](HERE.parents[1] / "step-first-preview.tsv")


class MemoryBenchmarkTest(unittest.TestCase):
    def test_recording(self):
        with (HERE / "results.tsv").open() as stream:
            reader = csv.DictReader(stream, delimiter="\t")
            self.assertEqual(reader.fieldnames, list(bench["COLUMNS"]))
            rows = list(reader)
        expected = itertools.product(("1", "2", "3"), ("stock", "parallel"), bench["MODELS"])
        self.assertCountEqual([(r["pass"], r["variant"], r["model"]) for r in rows], expected)
        for row in rows:
            bench["verify"](row, REF[row["model"]])
            self.assertGreater(float(row["wall_ms"]), 0)
            for stage in ("guard", "mesh", "render", "judge"):
                self.assertGreater(int(row[stage + "_us"]), 0)

    def test_reject_inactive_grid_and_changed_outputs(self):
        ref = REF["108.step"]
        valid = dict(ref, variant="parallel", threads=4, grids=30, parallel_grids=12)
        for change in ({"parallel_grids": 0}, {"grids": 1}, {"threads": 8}, {"variant": "stock"},
                       {"measurements_sha256": "-"}, {"png_sha256": "-"}, {"triangles": 1}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                bench["verify"]({**valid, **change}, ref)


if __name__ == "__main__":
    unittest.main()
