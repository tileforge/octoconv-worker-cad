"""OCCT bounding tolerance must not become thickness for a wire drawing."""
from importlib.machinery import SourceFileLoader
from pathlib import Path
from unittest.mock import Mock

from OCP.BRepAdaptor import BRepAdaptor_Curve
from OCP.BRepBuilderAPI import BRepBuilderAPI_MakeEdge
from OCP.GeomAbs import GeomAbs_BSplineCurve
from OCP.gp import gp_Pnt

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()


def spline(bend):
    poles = [gp_Pnt(0, 0, 5), gp_Pnt(1, 1, 5 + bend), gp_Pnt(2, 0, 5)]
    curve = Mock()
    curve.GetType.return_value = GeomAbs_BSplineCurve
    curve.BSpline().NbPoles.return_value = len(poles)
    curve.BSpline().Pole.side_effect = lambda i: poles[i - 1]
    return curve


if __name__ == "__main__":
    axes = {0: 0, 1: 0, 2: 5}
    assert mesh.constant_wire_axes(spline(0), axes) == {2: 5}
    assert mesh.constant_wire_axes(spline(1e-9), axes) == {}
    edge = BRepBuilderAPI_MakeEdge(gp_Pnt(0, 0, 5), gp_Pnt(1, 0, 5)).Edge()
    assert mesh.constant_wire_axes(BRepAdaptor_Curve(edge), axes) == {1: 0, 2: 5}
