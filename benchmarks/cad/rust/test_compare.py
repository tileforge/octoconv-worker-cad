import unittest

from compare import comparison, geometry


class ComparisonTest(unittest.TestCase):
    def setUp(self):
        self.base = dict(unit="mm", bbox={"min": [0, 0, 0], "max": [10, 20, 30]}, volume=6000, solids=1)

    def test_comparison_retains_wire_primitives(self):
        wire = dict(self.base, model="292.iges", mode="technical", triangles=0, segments=1266,
                    solids=0, volume=None, wall_ms=1, stage_us={})
        failed = dict(model="292.iges", mode="technical", error="no faces", wall_ms=1, stage_us={})
        for prefix, row in [("stock", comparison(wire, failed)), ("rust", comparison(failed, wire))]:
            self.assertEqual(row[prefix + "_triangles"], 0)
            self.assertEqual(row[prefix + "_segments"], 1266)
        self.assertIsNone(comparison(wire, failed)["rust_segments"])
        legacy = dict(wire, triangles=12)
        del legacy["segments"]
        self.assertEqual(comparison(legacy, failed)["stock_segments"], 0)

    def test_scales_length_and_volume(self):
        cm = dict(unit="cm", bbox={"min": [0, 0, 0], "max": [1, 2, 3]}, volume=6, solids=1)
        self.assertEqual(geometry(self.base, cm), ("matched", 0, 0))

    def test_flags_shifted_body_and_missing_mass(self):
        shifted = dict(self.base, bbox={"min": [0, 5, 0], "max": [10, 25, 30]}, volume=None)
        self.assertEqual(geometry(self.base, shifted), ("bounds+volume_presence", 5, None))
        self.assertEqual(geometry(self.base, dict(self.base, solids=2, volume=5000))[0], "solids+volume")

    def test_unavailable_values_do_not_establish_agreement(self):
        self.assertEqual(geometry(self.base, {"error": "failed"})[0], "stock_only")
        self.assertEqual(geometry(dict(self.base, unit="unspecified"), self.base)[0], "unverified_unit")
        sheet = dict(self.base, volume=None)
        self.assertEqual(geometry(sheet, sheet)[0], "no_volume")


if __name__ == "__main__":
    unittest.main()
