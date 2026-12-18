"""Check contact between separate solids sharing a receiver plane."""
from pathlib import Path
import runpy
import tempfile

import numpy as np

fixtures = runpy.run_path(str(Path(__file__).with_name("cad_auto_view_test.py")))
box, write, render = (fixtures[k] for k in ("box", "write", "render_with_verdict"))


def main():
    with tempfile.TemporaryDirectory() as work:
        src, dst = Path(work) / "joint.stl", Path(work) / "joint.png"
        plate = box(100, 100, 2, (0, 0, -1))

        def capture(gap, mode):
            foot = box(20, 20, 5, (0, 0, gap + 2.5))
            write(src, np.concatenate((plate, foot)))
            frame, _ = render(src, dst, "--view", "top", "--background", "transparent",
                              "--render-mode", mode)
            return frame

        touching = capture(0, "realistic")
        raised = capture(20, "realistic")
        technical = capture(0, "technical")
        assert np.array_equal(touching[:, :, 3], raised[:, :, 3])
        assert np.array_equal(touching[:, :, 3], technical[:, :, 3])
        # The wall of the foot projects to y=105. Its shadow deepens
        # immediately below the contact and softens as the gap opens.
        near = touching[101:104, 126:130, :3].mean()
        far = raised[86:102, 126:130, :3].mean()
        lit = touching[46:60, 126:130, :3].mean()
        assert near + 2 < far < lit - 10, (near, far, lit)
        assert np.ptp(technical[40:103, 128, 0]) < 4


if __name__ == "__main__":
    main()
