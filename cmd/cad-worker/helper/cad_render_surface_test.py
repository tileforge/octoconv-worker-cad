"""Image-level checks for the offscreen renderer. Run with the model image's Python."""
import itertools
import json
import math
import runpy
import struct
import subprocess
import sys
import tempfile
from pathlib import Path

import numpy as np
from vtkmodules.util.numpy_support import vtk_to_numpy
from vtkmodules.vtkIOImage import vtkPNGReader


def make_bushing(path, chamfer_boss=True):
    # A turned flange, with a chamfered outside diameter and a through bore.
    profile = [(0.5, 0), (1.9, 0), (2, 0.1), (2, 0.55), (1.9, 0.65),
               (1.1, 0.65)]
    profile.extend([(1.1, 1.55), (1, 1.65)] if chamfer_boss else [(1.1, 1.65)])
    profile.append((0.5, 1.65))
    rings = []
    for radius, z in profile:
        rings.append([(radius * math.cos(i * math.tau / 96),
                       radius * math.sin(i * math.tau / 96), z) for i in range(96)])
    facets = []
    for lower, upper in zip(rings, rings[1:] + rings[:1]):
        for i in range(96):
            j = (i + 1) % 96
            facets.extend([(lower[i], lower[j], upper[j]), (lower[i], upper[j], upper[i])])
    with path.open("wb") as f:
        f.write(bytes(80) + struct.pack("<I", len(facets)))
        for a, b, c in facets:
            f.write(struct.pack("<12fH", 0, 0, 0, *a, *b, *c, 0))


def render_with_verdict(src, dst, *options):
    output = subprocess.check_output([sys.executable, "-IB", str(Path(__file__).with_name("cad-render")),
                                      "--size", "256", *options, str(src), str(dst)])
    verdict = json.loads(output.decode().removeprefix("CADVERDICT "))
    reader = vtkPNGReader()
    reader.SetFileName(str(dst))
    reader.Update()
    scalars = reader.GetOutput().GetPointData().GetScalars()
    return vtk_to_numpy(scalars).reshape(256, 256, -1).astype(int), verdict


def render(src, dst, *options):
    return render_with_verdict(src, dst, *options)[0]


def test_projection(src, dst):
    # A translated, asymmetric tetrahedron distinguishes opposite views.
    vertices = np.array([[0, 0, 0], [4, 0, 0], [0, 3, 0], [0, 0, 2]]) + [1e6, -1e6, 12]
    with src.open("wb") as stream:
        stream.write(bytes(80) + struct.pack("<I", 4))
        for a, b, c in itertools.combinations(vertices, 3):
            stream.write(struct.pack("<12fH", 0, 0, 0, *a, *b, *c, 0))
    center = (vertices.min(axis=0) + vertices.max(axis=0)) / 2
    for view in ("front", "back", "left", "right", "top", "bottom", "iso"):
        frame, verdict = render_with_verdict(src, dst, "--view", view, "--background", "transparent")
        # VTK's reader delivers the bottom row first. Labels use PNG coordinates.
        ys, xs = np.nonzero(frame[::-1, :, 3] > 64)
        projection = np.asarray(verdict["projection"])
        points = np.column_stack((vertices - center, np.ones(4))) @ projection.T * 256
        for x, y in points:
            assert np.min(np.hypot(xs + 0.5 - x, ys + 0.5 - y)) < 3, (view, x, y)
        for coords, pixels in zip(points.T, (xs, ys)):
            assert abs(coords.min() - pixels.min()) < 2, view
            assert abs(coords.max() - pixels.max() - 1) < 2, view


def folded_sheet(path):
    # A horizontal base and an upright wall at its far end. Viewed from
    # directly above, only the shadow reveals the vertical face.
    a, b, c, d = (0, 0, 0), (2, 0, 0), (2, 2, 0), (0, 2, 0)
    e, f = (2, 2, 1), (0, 2, 1)
    faces = [(a, b, c), (a, c, d), (d, c, e), (d, e, f)]
    with path.open("wb") as stream:
        stream.write(bytes(80) + struct.pack("<I", len(faces)))
        for triangle in faces:
            stream.write(struct.pack("<12fH", 0, 0, 0, *triangle[0], *triangle[1], *triangle[2], 0))


def test_modes_and_shadow(src, dst):
    folded_sheet(src)
    opts = ["--view", "top", "--background", "transparent"]
    default = render(src, dst, *opts)
    technical = render(src, dst, *opts, "--render-mode", "technical")
    realistic = render(src, dst, *opts, "--render-mode", "realistic")
    assert np.array_equal(default, technical)
    assert np.array_equal(realistic, render(src, dst, *opts, "--material", "steel"))
    for frame in (technical, realistic):
        assert frame[0, 0, 3] == 0
        assert np.all(frame[32:224, 32:224, 3] == 255)
    # Across the shadow boundary the light fades over several pixels.
    row = realistic[32:224, 128, :3].mean(axis=1)
    low, high = row.min(), row.max()
    assert high - low > 15, (low, high)
    assert np.count_nonzero((row > low + 3) & (row < high - 3)) >= 2
    assert np.ptp(technical[32:224, 128, 0]) < 4


def test_technical_shoulder(src, dst):
    # From above, the vertical shoulder at radius 1.1 projects to zero width.
    # The parallel faces should differ subtly without a dark ring between them.
    make_bushing(src, chamfer_boss=False)
    frame = render(src, dst, "--view", "top", "--render-mode", "technical")
    row = frame[128, :, :3].mean(axis=1)
    boss, flange = row[170], row[210]
    assert 6 <= boss - flange <= 24, (boss, flange)
    assert row[170:211].min() >= flange - 2


def test_polished_sheet(src, dst):
    # A sheet facing the half-vector between the camera and the key light
    # should stay distinguishable from the background even at peak glare.
    for mode, slope_x, slope_y in (("technical", 0.18, -0.327), ("realistic", -0.13, -0.317)):
        corners = [(x, y, x * slope_x + y * slope_y) for x, y in ((-1,-1), (1,-1), (1,1), (-1,1))]
        with src.open("wb") as stream:
            stream.write(bytes(80) + struct.pack("<I", 2))
            for a, b, c in ((0, 1, 2), (0, 2, 3)):
                stream.write(struct.pack("<12fH", 0, 0, 0, *corners[a], *corners[b], *corners[c], 0))
        frame = render(src, dst, "--view", "top", "--render-mode", mode,
                       "--material", "aluminum", "--finish", "polished")
        luma = frame[64:192, 64:192, :3] @ [0.299, 0.587, 0.114]
        assert luma.max() <= 235, (mode, luma.max())


def test_tilted_strip(src, dst):
    for angle, width in ((-65, 0.25), (45, 0.75), (15, 1.0), (45, 1.25)):
        c, s = math.cos(math.radians(angle)), math.sin(math.radians(angle))
        # Fit the rotated strip inside the renderer's 6% margins, in pixels.
        length = (256 * 0.88 - width * min(abs(c), abs(s))) / max(abs(c), abs(s))
        corners = [(x*c - y*s, x*s + y*c, 0)
                   for x, y in ((-length/2, -width/2), (length/2, -width/2),
                                (length/2, width/2), (-length/2, width/2))]
        with src.open("wb") as stream:
            stream.write(bytes(80) + struct.pack("<I", 2))
            for a, b, d in ((0, 1, 2), (0, 2, 3)):
                stream.write(struct.pack("<12fH", 0, 0, 0, *corners[a], *corners[b], *corners[d], 0))
        frame = render(src, dst, "--view", "top", "--background", "transparent")
        # Only subpixel strips should gain the two-pixel wireframe.
        coverage = frame[:, :, 3].sum() / 255 / length
        assert (coverage > 1.75) == (width < 1), (angle, width, coverage)


def test_dense_surface():
    from vtkmodules.vtkFiltersCore import vtkCleanPolyData

    helper = runpy.run_path(str(Path(__file__).with_name("cad-render")))
    # Shared vertices, nearby distinct points and per-face colours. The
    # faster point lookup must keep the original cell and point ordering.
    x, y = np.meshgrid(np.arange(160), np.arange(160))
    grid = np.stack((x, y, x % 3), axis=-1).astype(np.float32)
    a, b = grid[:-1, :-1], grid[1:, 1:]
    tris = np.stack((a, grid[:-1, 1:], b, a, b, grid[1:, :-1]), axis=2).reshape(-1, 3, 3)
    tris[0, 1, 0] = np.nextafter(np.float32(1), np.float32(2))
    styles = np.zeros((len(tris), 4), dtype=np.uint8)
    styles[:, 0] = np.arange(len(tris)) % 256
    styles[:, 3] = 1
    poly = helper["triangle_polydata"](tris, styles, ("steel", "source", "bare"))
    reference = vtkCleanPolyData()
    reference.SetInputData(poly)
    reference.Update()
    actual = helper["clean_surface"](poly)
    for array in (lambda p: p.GetPoints().GetData(),
                  lambda p: p.GetPolys().GetConnectivityArray(),
                  lambda p: p.GetCellData().GetScalars()):
        assert np.array_equal(vtk_to_numpy(array(actual.GetOutput())),
                              vtk_to_numpy(array(reference.GetOutput())))


def test_technical_frame(src, dst):
    folded_sheet(src)
    frame, info = render_with_verdict(src, dst, "--view", "iso", "--background", "transparent")
    # The bend keeps the gentle depth gradient but has no noisy SSAO band.
    # Sample just inside the fold using the actual camera and model centre.
    samples = np.array([[x - 1, 0.96, -0.5, 1] for x in np.linspace(0.25, 1.75, 100)])
    xs, ys = (samples @ np.asarray(info["projection"]).T * 256).astype(int).T
    assert np.ptp(frame[::-1][ys, xs, 1]) <= 6
    # Four samples give fractional alpha on the isometric silhouette.
    assert set(np.unique(frame[:, :, 3])) == {0, 64, 128, 191, 255}

    make_bushing(src)
    # The renderer must choose the budget after resolving the camera.
    opts = ["--background", "transparent", "--dimension-fit", "190", "210", "175"]
    for view in ("iso", "top", "auto"):
        image, result = render_with_verdict(src, dst, "--view", view, *opts)
        ys, xs = np.nonzero(image[:, :, 3])
        limit = 190 if result["view"] == "iso" else 210
        assert np.ptp(xs) <= limit + 1 and np.ptp(ys) <= 176
        assert np.count_nonzero((image[:, :, 3] > 0) & (image[:, :, 3] < 255)) > 50
        if view == "auto":
            explicit = render(src, dst, "--view", result["view"], *opts)
            assert np.array_equal(image, explicit)


def main():
    test_dense_surface()
    with tempfile.TemporaryDirectory() as tmp:
        src, dst = Path(tmp) / "bushing.stl", Path(tmp) / "preview.png"
        test_technical_frame(src, dst)
        test_projection(src, dst)
        test_tilted_strip(src, dst)
        test_polished_sheet(src, dst)
        test_modes_and_shadow(src, dst)
        test_technical_shoulder(src, dst)
        make_bushing(src)
        # Deflate settings for the final and the transient PNG must produce
        # identical pixels, including coverage in the alpha channel.
        draft = render(src, dst, "--compression", "2", "--background", "transparent")
        final = render(src, dst, "--compression", "9", "--background", "transparent")
        assert np.array_equal(draft, final)

        # A face-on annulus has constant shading on its top. Ink would leave a
        # dark ring inside that face, especially around the through bore.
        face = render(src, dst, "--view", "top")
        row = face[128, :, :3].mean(axis=1)
        bore = np.flatnonzero(row[128:] < 245)[0] + 128
        assert min(row[bore:bore + 5]) >= row[bore + 8] - 12, row[bore:bore + 10]

        # MSAA coverage belongs in alpha. Compositing the transparent PNG on
        # white should reproduce the opaque frame, including antialiased rims.
        rgba = render(src, dst, "--view", "top", "--background", "transparent")
        alpha = rgba[:, :, 3:4]
        on_white = (rgba[:, :, :3] * alpha + 127) // 255 + 255 - alpha
        assert np.max(np.abs(on_white - face)) <= 3

        polished = render(src, dst, "--view", "top", "--material", "aluminum", "--finish", "polished")
        top_face = face[:, :, :3].mean(axis=2) < 225
        assert (polished[top_face].mean(axis=1) < 240).mean() > 0.9

        blue = ["--material", "aluminum", "--color", "blue"]
        anodized = render(src, dst, *blue, "--finish", "anodized")
        powder = render(src, dst, *blue, "--finish", "matte_powder_coat")
        copper = render(src, dst, "--material", "copper", "--background", "transparent")
        mask = (copper[:, :, 3] == 255) & (anodized[:, :, 0] < 220)
        assert mask.sum() > 5000
        assert copper[0, 0, 3] == 0
        for painted in (anodized, powder):
            assert np.mean(painted[mask, 2] - painted[mask, 0]) > 20
        assert np.mean(copper[mask, 0] - copper[mask, 2]) > 20
        assert np.abs(anodized[mask] - powder[mask]).mean() > 7
        tinted_copper = render(src, dst, "--material", "copper", "--color", "blue", "--finish", "anodized")
        assert np.abs(anodized[mask] - tinted_copper[mask]).mean() > 3

        # A flat STL viewed from its edge must still make a visible profile.
        src.write_bytes(bytes(80) + struct.pack("<I12fH", 1, 0, 0, 1, -1, 0, 0, 1, 0, 0, 0, 1, 0, 0))
        profile = render(src, dst, "--view", "front")
        ys, xs = np.nonzero(profile[:, :, :3].mean(axis=2) < 230)
        assert xs.max() - xs.min() > 180
        assert ys.max() - ys.min() < 5

        # Viewed along Y, this sheet in x=z projects diagonally across the frame.
        src.write_bytes(bytes(80) + struct.pack("<I12fH", 1, 0, 0, 0, -1, 0, -1, 1, 0, 1, 0, 1, 0, 0))
        diagonal = render(src, dst, "--view", "front")
        ys, xs = np.nonzero(diagonal[:, :, :3].mean(axis=2) < 230)
        assert np.unique(xs).size > 180 and np.unique(ys).size > 180
    print("ok")


if __name__ == "__main__":
    main()
