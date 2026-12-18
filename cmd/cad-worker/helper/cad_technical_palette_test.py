"""Technical palette and per-face color checks in the model image."""
from pathlib import Path
import runpy
import tempfile

import numpy as np

helpers = Path(__file__).parent
fixtures = runpy.run_path(str(helpers / "cad_auto_view_test.py"))
box, write, render = (fixtures[k] for k in ("box", "write", "render_with_verdict"))


def main():
    with tempfile.TemporaryDirectory() as work:
        src, dst = Path(work) / "block.stl", Path(work) / "preview.png"
        write(src, box(60, 40, 60))
        default, camera = render(src, dst)
        explicit, other = render(src, dst, "--render-mode", "technical")
        assert camera == other and np.array_equal(default, explicit)
        # VTK reads rows from the bottom. Stay away from the silhouette.
        for x, y, target in ((96, 107, (176, 175, 170)), (183, 107, (149, 144, 133)),
                             (128, 201, (184, 179, 165))):
            rgb = default[y-4:y+4, x-4:x+4, :3].mean(axis=(0, 1))
            assert np.max(np.abs(rgb - target)) < 12, (x, y, rgb)
        blue, _ = render(src, dst, "--render-mode", "technical", "--color", "blue")
        copper, _ = render(src, dst, "--render-mode", "technical", "--material", "copper")
        assert blue[107, 96, 2] > blue[107, 96, 0] + 30
        assert copper[107, 96, 0] > copper[107, 96, 2] + 30
        alpha, _ = render(src, dst, "--background", "transparent")
        assert alpha[0, 0, 3] == 0 and alpha[107, 96, 3] == 255
        assert np.array_equal(alpha[107, 96, :3], default[107, 96, :3])
    print("ok")


if __name__ == "__main__":
    main()
