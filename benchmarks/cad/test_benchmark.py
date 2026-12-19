"""Offline checks for the pinned manifest and paired benchmark accounting."""
import csv
import hashlib
import io
from pathlib import Path
import re
import tempfile
import unittest
from unittest.mock import patch

import report
import run


class CorpusTest(unittest.TestCase):
    def test_pinned_input_set(self):
        rows = run.records()
        self.assertEqual(len(rows), 300)
        self.assertEqual(len({r["sha256"] for r in rows}), 300)
        # Multiple NIST exports of the same case can differ by OCCT issue prefix.
        names = {re.sub(r"^bug[0-9]+_", "", Path(r["path"]).stem.casefold()) for r in rows}
        self.assertEqual(len(names), 300)
        for pos, row in enumerate(rows, 1):
            self.assertRegex(row["model"], rf"^{pos:03d}\.(step|iges|stl)$")
            self.assertIn(row["source"], run.SOURCES)
            self.assertRegex(row["sha256"], r"^[a-f0-9]{64}$")
        for fmt, expected in (("step", 150), ("stl", 100), ("iges", 50)):
            self.assertEqual(sum(r["model"].endswith("." + fmt) for r in rows), expected)

    def test_fetch_large_file_and_detect_local_corruption(self):
        data = b"x" * 4_000_002
        row = dict(model="101.step", path="test path/file.step", source="freecad",
                   sha256=hashlib.sha256(data).hexdigest(), bytes=str(len(data)))
        with tempfile.TemporaryDirectory() as work, patch.object(run, "records", return_value=[row]):
            root = Path(work)
            with patch.object(run, "urlopen", return_value=io.BytesIO(data)) as get:
                path, = run.corpus(root, True)
                self.assertIn("test%20path/file.step", get.call_args.args[0])
            self.assertEqual(path.read_bytes(), data)
            path.write_bytes(b"y" + data[1:])
            with self.assertRaisesRegex(ValueError, "checksum"):
                list(run.corpus(root, False))

    def test_bad_download_is_never_saved(self):
        row = dict(model="001.iges", path="sample.igs", source="occt",
                   sha256="0" * 64, bytes="3")
        with tempfile.TemporaryDirectory() as work, patch.object(run, "urlopen", return_value=io.BytesIO(b"bad")):
            path = Path(work) / row["model"]
            with self.assertRaisesRegex(ValueError, "checksum"):
                run.download_verified(row, path, 3)
            self.assertFalse(path.exists())


class ReportTest(unittest.TestCase):
    def test_pairing_retains_failures_and_rejects_missing_or_duplicate_attempts(self):
        model = "001.step"
        inputs = {model: "original"}
        rows = [dict(model=model, mode=mode, input_sha256="original", error="mesh_status", failed_stage="mesh",
                     wall_ms=2, peak_kib=100, stage_us={"mesh": 1900}) for mode in report.MODES]
        results = report.pair(rows, inputs)
        self.assertEqual(len(results), 2)
        row = report.flatten(results[model, "technical"])
        self.assertEqual((row["status"], row["mesh_us"], row["png_bytes"]), ("error", 1900, "-"))
        with self.assertRaisesRegex(ValueError, "duplicate"):
            report.pair(rows + rows, inputs)
        with self.assertRaisesRegex(ValueError, "missing"):
            report.pair(rows[:1], inputs)

        with self.assertRaisesRegex(ValueError, "input checksum"):
            report.pair(rows, {model: "different-export"})

    def test_wire_only_iges_does_not_claim_triangles(self):
        rows = [dict(model="292.iges", mode=mode, input_sha256="original", wall_ms=1, peak_kib=1,
                     intermediate_stl=False, png_bytes=1000, triangles=0, segments=50) for mode in report.MODES]
        self.assertEqual(len(report.pair(rows, {"292.iges": "original"})), 2)
        for wrong in ({"segments": 0}, {"triangles": 1}):
            with self.assertRaisesRegex(ValueError, "invalid output"):
                report.pair([dict(r, **wrong) for r in rows], {"292.iges": "original"})

    def test_measurement_changes_are_reported(self):
        def row(digest):
            return dict(measurements_sha256=digest, peak_kib=100, wall_ms=2, png_bytes=400)
        results = {("example", "technical"): row("A"), ("example", "realistic"): row("B")}
        with patch("builtins.print"):
            self.assertEqual(report.summary(results, ["example"]), ["example"])

    def test_published_results_cover_both_modes_once(self):
        for filename in ("results-300.tsv", "verified-300.tsv", "iges-300.tsv"):
            with self.subTest(filename=filename):
                self.check_published_results(filename)

    def check_published_results(self, filename):
        with Path(__file__).with_name(filename).open(encoding="utf-8") as file:
            table = list(csv.DictReader(file, delimiter="\t"))
        expected = [(r["model"], mode) for r in run.records() for mode in report.MODES]
        self.assertEqual([(r["model"], r["mode"]) for r in table], expected)
        for row in table:
            self.assertGreater(float(row["wall_ms"]), 0)
            self.assertGreater(int(row["peak_kib"]), 0)
            if row["status"] == "ok":
                self.assertGreater(int(row["png_bytes"]), 0)
                self.assertRegex(row["measurements_sha256"], r"^[0-9a-f]{64}$")
            else:
                self.assertEqual(row["status"], "error")
                self.assertNotEqual(row["error"], "-")
                self.assertNotEqual(row["failed_stage"], "-")

    def test_iges_recovery_preserves_prior_measurements(self):
        def successes(name):
            with Path(__file__).with_name(name).open(encoding="utf-8") as f:
                return {(r["model"], r["mode"]): r["measurements_sha256"]
                        for r in csv.DictReader(f, delimiter="\t") if r["status"] == "ok"}

        old = successes("verified-300.tsv")
        new = successes("iges-300.tsv")
        self.assertEqual(len(new), 580)
        self.assertTrue(old.items() <= new.items())
        recovered = ("255", "267", "276", "282", "286", "292")
        self.assertEqual(new.keys() - old.keys(),
                         {(n + ".iges", mode) for n in recovered for mode in report.MODES})
        for model, mode in new:
            self.assertEqual(new[model, mode], new[model, "technical"])
            self.assertEqual(new[model, mode], new[model, "realistic"])

    def test_nearest_rank(self):
        self.assertEqual(report.p95(list(reversed(range(1, 21)))), 19)


if __name__ == "__main__":
    unittest.main()
