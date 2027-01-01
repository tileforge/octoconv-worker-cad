#!/opt/venv/bin/python -IB
"""Physical descriptors for placed, closed STEP solids in millimetres."""

import json
import math
import sys

from OCP.BRep import BRep_Tool
from OCP.BRepBuilderAPI import BRepBuilderAPI_Transform
from OCP.BRepCheck import BRepCheck_Analyzer
from OCP.BRepGProp import BRepGProp
from OCP.GProp import GProp_GProps
from OCP.IFSelect import IFSelect_RetDone
from OCP.Interface import Interface_Static
from OCP.STEPControl import STEPControl_Reader
from OCP.TopAbs import TopAbs_FACE, TopAbs_SHELL, TopAbs_SOLID, TopAbs_VERTEX
from OCP.TopoDS import TopoDS
from OCP.TopExp import TopExp_Explorer
from OCP.gp import gp_Pnt, gp_Trsf, gp_Vec

from cad_holes import detect, MAX_FACES, parts

MAX_SOLIDS = 10000

def check_import(checks):
    checks.Start()
    while checks.More():
        if checks.Value().NbFails():
            raise ValueError("incomplete STEP import")
        checks.Next()


def read_step(path):
    reader = STEPControl_Reader()
    if not Interface_Static.SetCVal_s("xstep.cascade.unit", "MM"):
        raise RuntimeError("unit configuration")
    if reader.ReadFile(path) != IFSelect_RetDone:
        raise ValueError("unreadable STEP")
    check_import(reader.WS().ModelCheckList(False))
    roots = reader.NbRootsForTransfer()
    if not roots or reader.TransferRoots() != roots:
        raise ValueError("incomplete STEP transfer")
    check_import(reader.WS().TransferReader().TransientProcess().CheckList(True))
    return reader.OneShape()


def bounded(value, maximum, allow_zero=False):
    if not math.isfinite(value) or value > maximum or value < 0 or (value == 0 and not allow_zero):
        raise ValueError("invalid physical quantity")
    return value


def fingerprint(shape):
    anchor = None if shape.IsNull() else next(parts(shape, TopAbs_VERTEX), None)
    if anchor is None or TopExp_Explorer(shape, TopAbs_FACE, TopAbs_SOLID).More():
        raise ValueError("expected only solids")
    if any(i >= MAX_SOLIDS for i, _ in enumerate(parts(shape, TopAbs_SOLID))):
        raise OverflowError()
    if any(i >= MAX_FACES for i, _ in enumerate(parts(shape, TopAbs_FACE))):
        raise OverflowError()
    # Keep inertia calculations local to avoid cancellation for distant placements.
    shift = gp_Trsf()
    shift.SetTranslation(gp_Vec(BRep_Tool.Pnt_s(TopoDS.Vertex(anchor)), gp_Pnt()))
    shape = BRepBuilderAPI_Transform(shape, shift, True).Shape()
    solids = list(parts(shape, TopAbs_SOLID))
    closed = solids and all(BRep_Tool.IsClosed_s(s) for s in parts(shape, TopAbs_SHELL))
    if not closed or not BRepCheck_Analyzer(shape).IsValid():
        raise ValueError("invalid solid")
    props, surface = GProp_GProps(), GProp_GProps()
    for solid in solids:
        body = GProp_GProps()
        BRepGProp.VolumeProperties_s(solid, body, 1e-8, True)
        bounded(body.Mass(), 1e30)
        props.Add(body)
    BRepGProp.SurfaceProperties_s(shape, surface, 1e-8)
    mass = bounded(props.Mass(), 1e30)
    centre = props.CentreOfMass().Coord()
    moments = sorted(bounded(m / mass, 1e20) for m in props.PrincipalProperties().Moments())
    holes = []
    for h in detect(solids, max_solids=MAX_SOLIDS):
        midpoint = [(a + b) / 2 for a, b in zip(h["start_mm"], h["end_mm"])]
        holes.append(dict(diameter_mm=bounded(h["diameter_mm"], 1e10),
                          depth_mm=bounded(h["depth_mm"], 1e10),
                          offset_mm=bounded(math.dist(centre, midpoint), 1e10, True)))
    holes.sort(key=lambda h: (h["diameter_mm"], h["depth_mm"], h["offset_mm"]))
    return dict(schema_version=1, volume_mm3=mass, area_mm2=bounded(surface.Mass(), 1e20),
                solids=len(solids), moments_mm2=moments, holes=holes)


if __name__ == "__main__":
    try:
        raw = json.dumps(fingerprint(read_step(sys.argv[1])), separators=(",", ":"), allow_nan=False)
        if len(raw) > 65536:
            raise OverflowError()
    except OverflowError:
        sys.exit(3)
    except Exception:
        sys.exit(2)
    with open(sys.argv[2], "x", encoding="ascii") as output:
        output.write(raw)
