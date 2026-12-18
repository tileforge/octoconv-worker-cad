"""Check grain direction, repeatability and image coverage in the model image."""
from pathlib import Path
import runpy
import tempfile

import numpy as np

helpers = Path(__file__).parent
fixtures = runpy.run_path(str(helpers / "cad_auto_view_test.py"))
box, write, render = (fixtures[name] for name in ("box", "write", "render_with_verdict"))


def variation(frame):
    # A flat, fully covered patch away from the silhouette and shadows.
    patch = frame[80:176, 80:176, :3].mean(axis=2)
    return tuple(np.abs(np.diff(patch, axis=i)).mean() for i in (0, 1))


def main():
    with tempfile.TemporaryDirectory() as work:
        source, output = Path(work) / "plate.stl", Path(work) / "frame.png"
        opts = ["--view", "top", "--background", "transparent", "--material", "steel"]
        # On an end face the longest model axis points at the camera.
        # The strokes should follow the longer axis in the visible face.
        for width, height, length in [(80, 60, 5), (60, 80, 5), (80, 60, 100)]:
            write(source, box(width, height, length))
            brushed, verdict = render(source, output, *opts, "--finish", "brushed")
            blasted, other = render(source, output, *opts, "--finish", "sandblasted")
            assert verdict == other
            assert np.all(brushed[80:176, 80:176, 3] == 255)
            assert np.array_equal(brushed[:, :, 3], blasted[:, :, 3])
            dy, dx = variation(brushed)
            across, along = (dy, dx) if width > height else (dx, dy)
            assert across > max(1, 3 * along), (across, along)
            dy, dx = variation(blasted)
            assert min(dx, dy) > 1 and 0.65 < dx / dy < 1.55, (dx, dy)
            for finish, original in [("brushed", brushed), ("sandblasted", blasted)]:
                repeat, _ = render(source, output, *opts, "--finish", finish)
                assert np.array_equal(original, repeat), finish
                fast, _ = render(source, output, *opts, "--finish", finish, "--render-mode", "technical")
                assert max(variation(fast)) < 0.5
    print("ok")


if __name__ == "__main__":
    main()
