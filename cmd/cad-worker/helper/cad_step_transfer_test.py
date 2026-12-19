"""STEP continuity metadata is optional only for the lifetime of a preview transfer."""
from importlib.machinery import SourceFileLoader
from pathlib import Path
import tempfile
from unittest.mock import patch

from OCP.BRepPrimAPI import BRepPrimAPI_MakeCylinder
from OCP.IFSelect import IFSelect_RetDone
from OCP.Interface import Interface_Static
from OCP.STEPControl import STEPControl_Reader, STEPControl_Writer, STEPControl_AsIs

mesh = SourceFileLoader("cadmesh", str(Path(__file__).with_name("cad-mesh"))).load_module()
KEY = "read.encoderegularity.angle"


def main():
    STEPControl_Reader()
    assert Interface_Static.SetRVal_s(KEY, 0.035)
    with mesh.preview_step_transfer(False):
        assert Interface_Static.RVal_s(KEY) == 0.035
    try:
        with mesh.preview_step_transfer(True):
            assert Interface_Static.RVal_s(KEY) == 0
            raise RuntimeError("interrupted")
    except RuntimeError:
        pass
    assert Interface_Static.RVal_s(KEY) == 0.035

    with tempfile.TemporaryDirectory() as work:
        src = str(Path(work) / "part.step")
        writer = STEPControl_Writer()
        assert writer.Transfer(BRepPrimAPI_MakeCylinder(2, 5).Shape(), STEPControl_AsIs) == IFSelect_RetDone
        assert writer.Write(src) == IFSelect_RetDone

        for colors, preview in ((False, True), (True, True), (False, False)):
            with tempfile.TemporaryFile() as fd, tempfile.TemporaryFile() as buf:
                with patch.object(mesh, "preview_step_transfer", wraps=mesh.preview_step_transfer) as scoped:
                    status = mesh.run("step", src, str(Path(work) / "out.stl"), fd.fileno(),
                                      "standard", "", buf.fileno() if preview else None, 10000, colors)
                    scoped.assert_called_once_with(preview)
                assert status == 0
                assert Interface_Static.RVal_s(KEY) == 0.035


if __name__ == "__main__":
    main()
