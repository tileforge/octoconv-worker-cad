"""Offline checks for the transfer benchmark and the recorded comparison."""
import csv
import itertools
from pathlib import Path
import runpy
import unittest

HERE = Path(__file__).resolve().parent
bench = runpy.run_path(str(HERE / "run.py"))
verify = bench["verify"]


class TransferTest(unittest.TestCase):
    def test_reject_mismatch_and_inactive_experiment(self):
        active = {"grids": 15, "parallel_grids": 9}
        idle = {"grids": 0, "parallel_grids": 0}
        with self.assertRaisesRegex(ValueError, "changed B-rep"):
            verify("108.step", "parallel", active, b"abc", b"abd")
        for mode in ("serial", "parallel"):
            with self.assertRaisesRegex(ValueError, "did not exercise"):
                verify("111.step", mode, idle, b"abc", b"abc")
        with self.assertRaisesRegex(ValueError, "unexpected parallel grid"):
            verify("108.step", "serial", active, b"abc", b"abc")
        verify("114.step", "parallel", idle, b"abc", b"abc")

    def test_recorded_results(self):
        with (HERE.parent / "models.tsv").open() as stream:
            inputs = {r["model"]: r["sha256"] for r in csv.DictReader(stream, delimiter="\t")}
        with (HERE / "results.tsv").open() as stream:
            rows = list(csv.DictReader(stream, delimiter="\t"))
        models = bench["MODELS"]
        variants = [v[0] for v in bench["VARIANTS"]]
        expected = itertools.product(("1", "2", "3"), variants, models)
        self.assertCountEqual([(r["run"], r["variant"], r["model"]) for r in rows], expected)
        for name in models:
            group = [row for row in rows if row["model"] == name]
            ref = next(row for row in group if row["variant"] == "stock")
            for row in group:
                self.assertEqual(row["input_sha256"], inputs[name])
                self.assertRegex(row["brep_sha256"], r"^[0-9a-f]{64}$")
                metrics = {k: int(row[k]) for k in bench["METRICS"]}
                verify(name, row["variant"], metrics, row["brep_sha256"], ref["brep_sha256"])
                for key in ("solids", "faces", "roots"):
                    self.assertGreater(metrics[key], 0)
                    self.assertEqual(row[key], ref[key])
                self.assertGreater(metrics["transfer_us"], 0)
                self.assertLessEqual(metrics["parallel_grids"], metrics["grids"])


if __name__ == "__main__":
    unittest.main()
