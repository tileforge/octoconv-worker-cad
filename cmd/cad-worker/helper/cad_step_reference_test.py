"""The OCCT reference for a retry must describe the entire STEP assembly."""
import os
import tempfile
import time
from importlib.machinery import SourceFileLoader
from pathlib import Path
from unittest.mock import patch

import numpy as np

from OCP.BRep import BRep_Builder
from OCP.BRepBuilderAPI import BRepBuilderAPI_MakeEdge, BRepBuilderAPI_MakeVertex
from OCP.BRepPrimAPI import BRepPrimAPI_MakeBox
from OCP.IFSelect import IFSelect_RetDone
from OCP.STEPControl import STEPControl_AsIs, STEPControl_Reader, STEPControl_Writer
from OCP.TopAbs import TopAbs_FACE
from OCP.TopExp import TopExp_Explorer
from OCP.TopoDS import TopoDS_Compound
from OCP.gp import gp_Pnt

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def check_unit_references():
    mm = b"#12 = (LENGTH_UNIT() SI_UNIT(.MILLI.,.METRE.));"
    inch = b"#12 = (LENGTH_UNIT() CONVERSION_BASED_UNIT('INCH',#14));"
    assert mesh.length_unit_of(mm, b"12") == ("mm", "millimetre")
    assert mesh.length_unit_of(mm, b"1") is None
    for prefix in (b"X", b"7", b"z"):
        assert mesh.length_unit_of(prefix + inch + b"\n" + mm, b"12") == ("mm", "millimetre")
    assert mesh.length_unit_of(b"\r\n" + inch + mm, b"12") == ("inch", "INCH")


def check_wire_retry():
    vertices = np.array([[0, 0, 0], [1, 0, 0], [0, 1, 0], [0, 0, 1]], dtype="<f4")
    tet = vertices[[[0, 2, 1], [0, 1, 3], [0, 3, 2], [1, 2, 3]]]
    collapsed = np.concatenate([tet, vertices[[[0, 0, 1]]]])
    assert np.array_equal(mesh.compact_retry_faces(collapsed, [1, 1, 1, 2]), tet)
    # Removing a duplicate point must never eliminate a whole source face.
    assert mesh.compact_retry_faces(collapsed, [1] * 5) is None
    assert mesh.compact_retry_faces(tet[1:], [1] * 3) is None
    flipped = tet.copy()
    flipped[0] = flipped[0, ::-1]
    assert mesh.compact_retry_faces(flipped, [1] * 4) is None
    box = {"min": [0, 0, 0], "max": [1, 1, 1]}
    ref = {"draft": {"bbox": box, "bodies": [{"bbox": box}]},
           "bodies": [{"volume": 1/6, "area": 1.5 + 3**0.5 / 2}]}
    assert mesh.retry_matches_reference([tet], ref)
    assert not mesh.retry_matches_reference([tet, tet], ref)
    assert not mesh.retry_matches_reference([tet + 1], ref)
    assert not mesh.retry_matches_reference([tet[:, ::-1]], ref)
    for field in ("volume", "area"):
        original = ref["bodies"][0][field]
        ref["bodies"][0][field] *= 1.02
        assert not mesh.retry_matches_reference([tet], ref)
        ref["bodies"][0][field] = original


def check_wire_deadline():
    with patch.dict(os.environ, {"CAD_WIRE_CUTOFF": str(time.time() + 1)}):
        with patch.object(os, "fork", side_effect=AssertionError("no retry budget")):
            assert mesh.bounded_wire_retry(None, 1, 10) is None

    def stall(*args):
        time.sleep(15)

    with patch.dict(os.environ, {"CAD_WIRE_CUTOFF": str(time.time() + 60)}):
        with patch.object(mesh, "retry_wire_solids", side_effect=stall):
            start = time.monotonic()
            assert mesh.bounded_wire_retry(None, 1, 10) is None
            assert 1.5 < time.monotonic() - start < 6


def check_assembly_measurements():
    builder = BRep_Builder()
    assembly = TopoDS_Compound()
    builder.MakeCompound(assembly)
    for i in range(19):
        builder.Add(assembly, BRepPrimAPI_MakeBox(gp_Pnt(10*i, 0, 0), i+1, 2, 3).Shape())
    serial = mesh.solid_summary(assembly)
    assert serial[0:2] == (19, 19)
    assert mesh.step_reference_box(assembly, serial[-1]) == mesh.document_box(assembly)
    with patch.object(os, "sched_getaffinity", return_value=set(range(8))):
        with patch.object(os, "fork", wraps=os.fork) as fork:
            assert mesh.solid_summary(assembly, parallel=True) == serial
            assert fork.call_count == 3
        with patch.object(os, "fork", side_effect=OSError):
            assert mesh.solid_summary(assembly, parallel=True) == serial
        with patch.object(mesh, "ASSEMBLY_BATCH", 18), patch.object(os, "fork", side_effect=AssertionError):
            assert mesh.solid_summary(assembly, parallel=True) == serial

    def mixed(i):
        return i % 3 + 1, [i, 0, 0], [i+1, 1, 1], float(i), 2.0

    with patch.object(mesh, "measure_solid", side_effect=mixed):
        assert list(mesh.parallel_measurements(range(19), 4)) == [mixed(i) for i in range(19)]

    def fail_child(i):
        if i == 1:
            raise ValueError("child error")
        return mixed(i)

    with patch.object(mesh, "measure_solid", side_effect=fail_child), \
         patch.object(mesh, "shape_count", return_value=1):
        try:
            # All consumers run in children so index 1 cannot go to the parent.
            with mesh.measuring_solids(range(19), 4, background=True) as finish:
                finish()
        except ValueError as exc:
            assert "process failed" in str(exc)
        else:
            raise AssertionError("incomplete assembly was accepted")


def main():
    check_assembly_measurements()
    check_unit_references()
    check_wire_retry()
    check_wire_deadline()
    with tempfile.TemporaryDirectory() as tmp:
        src = str(Path(tmp) / "pair.step")
        writer = STEPControl_Writer()
        for side, offset in [(1, 0), (2, 10)]:
            box = BRepPrimAPI_MakeBox(gp_Pnt(offset, 0, 0), side, 3, 4).Shape()
            assert writer.Transfer(box, STEPControl_AsIs) == IFSelect_RetDone
        assert writer.Write(src) == IFSelect_RetDone
        reader = STEPControl_Reader()
        assert reader.ReadFile(src) == IFSelect_RetDone
        assert reader.TransferRoots() == reader.NbRootsForTransfer()
        shape = reader.OneShape()
        expected = mesh.document_box(shape)
        with patch.object(mesh, "document_box", wraps=mesh.document_box) as measured:
            ref = mesh.step_reference(reader, shape, src)
            assert measured.call_count == 2
        assert ref["draft"]["bbox"] == dict(zip(("min", "max"), expected))
        boxes = ref["draft"]["bodies"]
        tip = gp_Pnt(50, 10, 20)
        for extra in [BRepBuilderAPI_MakeVertex(tip).Vertex(),
                      BRepBuilderAPI_MakeEdge(gp_Pnt(30, 0, 0), tip).Edge()]:
            compound = TopoDS_Compound()
            builder = BRep_Builder()
            builder.MakeCompound(compound)
            builder.Add(compound, shape)
            builder.Add(compound, extra)
            bounds = mesh.step_reference_box(compound, boxes)
            assert bounds == mesh.document_box(compound)
            assert bounds[1][0] >= 50
        assert ref["draft"]["solids"] == ref["draft"]["closed_solids"] == 2
        assert sorted(round(x["volume"], 6) for x in ref["bodies"]) == [12, 24]
        assert sorted(round(x["area"], 6) for x in ref["bodies"]) == [38, 52]
        face = TopExp_Explorer(shape, TopAbs_FACE).Current()
        assert mesh.step_reference(reader, face, src) is None
        with patch.object(mesh, "load_failures", return_value=["missing geometry"]):
            assert mesh.step_reference(reader, shape, src) is None
        with patch.object(mesh, "step_declared", return_value=("inch", "")):
            assert mesh.step_reference(reader, shape, src) is None


if __name__ == "__main__":
    main()
