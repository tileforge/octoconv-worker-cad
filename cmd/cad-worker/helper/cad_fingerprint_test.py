"""Run with the model worker's OCP interpreter."""

import math
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from OCP.BRepAlgoAPI import BRepAlgoAPI_Cut
from OCP.BRepBuilderAPI import BRepBuilderAPI_Transform
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox, BRepPrimAPI_MakeCylinder
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Writer
from OCP.TopoDS import TopoDS_Shape
from OCP.gp import gp_Ax1, gp_Ax2, gp_Dir, gp_Pnt, gp_Trsf, gp_Vec

from cad_fingerprint import bounded, fingerprint, read_step


class FingerprintTests(unittest.TestCase):
    def roundtrip(self, shape):
        with tempfile.TemporaryDirectory() as directory:
            path = str(Path(directory) / "placed.step")
            writer = STEPControl_Writer()
            writer.Transfer(shape, STEPControl_AsIs)
            writer.Write(path)
            return fingerprint(read_step(path))

    def test_physical_descriptors(self):
        box = BRepPrimAPI_MakeBox(40., 20., 10.).Shape()
        plain = self.roundtrip(box)
        self.assertEqual(plain["holes"], [])
        self.assertEqual(plain["solids"], 1)
        self.assertAlmostEqual(plain["volume_mm3"], 8000)
        self.assertAlmostEqual(plain["area_mm2"], 2800)
        for value, expected in zip(plain["moments_mm2"], [500, 1700, 2000], strict=True):
            self.assertAlmostEqual(value, expected / 12)

        axis = gp_Ax2(gp_Pnt(8, 6, -1), gp_Dir(0, 0, 1))
        drilled = BRepAlgoAPI_Cut(box, BRepPrimAPI_MakeCylinder(axis, 2., 12.).Shape()).Shape()
        sample = self.roundtrip(drilled)
        self.assertEqual(len(sample["holes"]), 1)
        self.assertAlmostEqual(sample["volume_mm3"], 8000 - 40 * math.pi)
        hole = sample["holes"][0]
        self.assertAlmostEqual(hole["offset_mm"], math.hypot(12, 4) * 8000 / sample["volume_mm3"])
        self.assertAlmostEqual(hole["diameter_mm"], 4)
        self.assertAlmostEqual(hole["depth_mm"], 10)
        rigid, scale = gp_Trsf(), gp_Trsf()
        rigid.SetRotation(gp_Ax1(gp_Pnt(), gp_Dir(1, 2, 3)), 0.72)
        rigid.SetTranslationPart(gp_Vec(350, -150, 123))
        scale.SetScale(gp_Pnt(), 2.)
        for transform, factor in [(rigid, 1), (scale, 2)]:
            actual = self.roundtrip(BRepBuilderAPI_Transform(drilled, transform, True).Shape())
            self.assertAlmostEqual(actual["volume_mm3"], sample["volume_mm3"] * factor**3)
            self.assertAlmostEqual(actual["area_mm2"], sample["area_mm2"] * factor**2)
            for m, expected in zip(actual["moments_mm2"], sample["moments_mm2"], strict=True):
                self.assertAlmostEqual(m, expected * factor**2)
            self.assertEqual(len(actual["holes"]), 1)
            for field in ("diameter_mm", "depth_mm", "offset_mm"):
                self.assertAlmostEqual(actual["holes"][0][field], hole[field] * factor)

    def test_distant_placement(self):
        p = gp_Pnt(1e8, -1e8, 1e8)
        placed = fingerprint(BRepPrimAPI_MakeBox(p, 40., 20., 10.).Shape())
        for value, expected in zip(placed["moments_mm2"], [500, 1700, 2000], strict=True):
            self.assertAlmostEqual(value, expected / 12)

    def test_invalid_geometry(self):
        with self.assertRaises(ValueError):
            fingerprint(TopoDS_Shape())
        with self.assertRaises(ValueError):
            fingerprint(BRepPrimAPI_MakeBox(1., 1., 1.).TopFace())
        with self.assertRaises(ValueError):
            fingerprint(BRepPrimAPI_MakeBox(1., 1., 1.).Solid().Reversed())
        with tempfile.NamedTemporaryFile() as bad:
            bad.write(b"not STEP")
            bad.flush()
            with self.assertRaises(ValueError):
                read_step(bad.name)

    def test_bounds(self):
        for value in [0, -1, math.inf, math.nan, 2e30]:
            with self.assertRaises(ValueError):
                bounded(value, 1e30)
        box = BRepPrimAPI_MakeBox(2., 3., 4.).Shape()
        with patch("cad_holes.solid_holes", return_value=[{}] * 257):
            with self.assertRaises(OverflowError):
                fingerprint(box)
