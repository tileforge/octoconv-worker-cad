"""Recognition of closed prismatic cuts and straight, constant-radius blends."""

from math import degrees, dist, isclose, sqrt, tau
import json
import time

from OCP.BRep import BRep_Tool
from OCP.BRepAdaptor import BRepAdaptor_Curve, BRepAdaptor_Surface
from OCP.BRepTools import BRepTools
from OCP.GeomAbs import GeomAbs_Circle, GeomAbs_Cylinder, GeomAbs_Line
from OCP.TopAbs import TopAbs_EDGE, TopAbs_WIRE
from OCP.TopoDS import TopoDS

from cad_holes import EPS, MAX_RESULT, changes, difference, dot, parallel, parts

MAX_ITEMS = 128
GROUPS = ("pocket", "slot", "fillet")


def norm(v):
    return sqrt(dot(v, v))


def unit(v):
    length = norm(v)
    if length <= EPS:
        raise ValueError("zero direction")
    return tuple(x / length for x in v)


def cross(a, b):
    x, y, z = a
    u, v, w = b
    return y * w - z * v, z * u - x * w, x * v - y * u


def shift(p, v, d):
    return tuple(x + y * d for x, y in zip(p, v))


def midpoint(a, b):
    return tuple((x + y) / 2 for x, y in zip(a, b))


def ends(curve):
    return curve.Value(curve.FirstParameter()).Coord(), curve.Value(curve.LastParameter()).Coord()


def near(x, y):
    return isclose(x, y, rel_tol=1e-8, abs_tol=EPS)


def adjacent(neighbours, key, current):
    ids = neighbours[key]
    if len(ids) != 2 or current not in ids or ids[0] == ids[1]:
        return None
    return ids[0] if ids[1] == current else ids[1]


def profile(curves, axis):
    """Check an entire rectangular, rounded rectangular or obround wire.

    Use a local basis. A STEP writer can split straight runs and circular
    ends at arbitrary parameters, including at the cylinder seam.
    """
    lines, arcs = [], []
    for curve in curves:
        a, b = ends(curve)
        if curve.GetType() == GeomAbs_Line:
            if dist(a, b) <= EPS:
                return None
            lines.append((dist(a, b), a, b))
        elif curve.GetType() == GeomAbs_Circle:
            c = curve.Circle()
            sweep = curve.LastParameter() - curve.FirstParameter()
            if not parallel(c.Axis().Direction().Coord(), axis) or sweep > tau / 2 + EPS:
                return None
            middle = curve.Value((curve.FirstParameter() + curve.LastParameter()) / 2).Coord()
            arcs.append((c.Radius(), c.Location().Coord(), sweep, a, b, middle))
        else:
            return None
    if len(lines) < 2:
        return None
    radius = arcs[0][0] if arcs else 0.0
    if arcs and (not near(sum(arc[2] for arc in arcs), tau) or radius <= EPS):
        return None
    _, origin, end = max(lines)
    x = unit(difference(end, origin))
    y = unit(cross(axis, x))

    def bounds(d):
        positions = [dot(difference(p, origin), d) for _, a, b in lines for p in (a, b)]
        for _, c, *_ in arcs:
            v = dot(difference(c, origin), d)
            positions.extend([v - radius, v + radius])
        return min(positions), max(positions)

    lo, hi = bounds(x)
    left, right = bounds(y)
    centre = shift(shift(origin, x, (hi + lo) / 2), y, (left + right) / 2)
    length, width = hi - lo, right - left
    if width > length:
        length, width = width, length
        x, y = y, x
    if width <= EPS or width < 2 * radius - EPS or length <= 2 * radius + EPS:
        return None

    # Every straight run must be on a supporting line, and the arcs must
    # occupy only the corresponding exterior quadrants. Reject L shapes,
    # dogbones, re-entrant corners, and interrupted cuts.
    def xy(p):
        v = difference(p, centre)
        return dot(v, x), dot(v, y)

    hx, hy = length / 2, width / 2
    for _, a, b in lines:
        u, v = xy(a)
        i, j = xy(b)
        horizontal = near(v, j) and near(abs(v), hy) and max(abs(u), abs(i)) <= hx - radius + EPS
        vertical = near(u, i) and near(abs(u), hx) and max(abs(v), abs(j)) <= hy - radius + EPS
        if not (horizontal or vertical):
            return None
    for r, c, _, *points in arcs:
        u, v = xy(c)
        if not (near(r, radius) and near(abs(u), hx - r) and near(abs(v), hy - r)):
            return None
        for p in points:
            i, j = xy(p)
            if (abs(u) > EPS and (i - u) * (1 if u > 0 else -1) < -EPS) or (
                abs(v) > EPS and (j - v) * (1 if v > 0 else -1) < -EPS
            ):
                return None
    if not near(sum(line[0] for line in lines), 2 * (length + width - 4 * radius)):
        return None
    return {
        "length_mm": length,
        "width_mm": width,
        "radius_mm": radius,
        "direction": x,
        "axis": axis,
        "center_mm": centre,
    }


def opposite(rim, wall, axis, topology):
    """Follow a single vertical wall to its translated rim."""
    faces, planes, neighbours = topology
    curve = BRepAdaptor_Curve(rim)
    if wall is None:
        return None
    if curve.GetType() == GeomAbs_Line:
        if wall not in planes or abs(dot(planes[wall], axis)) > 1e-7:
            return None
    elif curve.GetType() == GeomAbs_Circle:
        surface = BRepAdaptor_Surface(faces[wall])
        if surface.GetType() != GeomAbs_Cylinder or not parallel(
            surface.Cylinder().Axis().Direction().Coord(), axis
        ):
            return None
    else:
        return None
    a, b = ends(curve)
    result = None
    generators = []
    for other in parts(faces[wall], TopAbs_EDGE):
        if other.IsSame(rim):
            continue
        edge = TopoDS.Edge(other)
        if BRep_Tool.Degenerated_s(edge):
            return None
        c = BRepAdaptor_Curve(edge)
        if c.GetType() == GeomAbs_Line and parallel(c.Line().Direction().Coord(), axis):
            generators.append(hash(edge))
            continue
        if result or c.GetType() != curve.GetType():
            return None
        u, v = ends(c)
        depth = dot(difference(u, a), axis)
        if depth <= EPS:
            return None
        sa, sb = shift(a, axis, depth), shift(b, axis, depth)
        if min(max(dist(sa, u), dist(sb, v)), max(dist(sa, v), dist(sb, u))) > EPS:
            return None
        if c.GetType() == GeomAbs_Circle:

            def mid(s):
                return s.Value((s.FirstParameter() + s.LastParameter()) / 2).Coord()

            if dist(shift(mid(curve), axis, depth), mid(c)) > EPS:
                return None
        result = (adjacent(neighbours, hash(edge), wall), hash(edge), depth, generators)
    return result if len(generators) == 2 else None


def pocket(index, wire, topology, ring_faces, used):
    faces, planes, neighbours = topology
    axis = tuple(-x for x in planes[index])
    edges = [TopoDS.Edge(e) for e in parts(wire, TopAbs_EDGE)]
    if not 4 <= len(edges) <= 64:
        return None
    shape = profile([BRepAdaptor_Curve(e) for e in edges], axis)
    if not shape:
        return None
    walls = set()
    far = set()
    seams = set()
    depth = None
    bottoms = set()
    for edge in edges:
        wall = adjacent(neighbours, hash(edge), index)
        if wall in used or wall in walls:
            return None
        opposite_edge = opposite(edge, wall, axis, topology)
        if opposite_edge is None:
            return None
        other, key, d, vertical = opposite_edge
        if other not in planes or not parallel(planes[other], axis):
            return None
        if depth is not None and not near(d, depth):
            return None
        bottoms.add(other)
        depth = d
        walls.add(wall)
        far.add(key)
        seams.update(vertical)
    if any(len(neighbours[e]) != 2 or not set(neighbours[e]).issubset(walls) for e in seams):
        return None
    if len(bottoms) == 1:
        bottom = next(iter(bottoms))
        outside = ring_faces.get((bottom, frozenset(far)))
        if outside is None or outside != (dot(planes[bottom], axis) < 0):
            return None
    else:
        # Boolean unions often leave the flat floor split into a central
        # rectangle and two half disks. Cancel only shared coplanar edges.
        perimeter = set()
        queue = list(bottoms)
        for bottom in queue:
            if dot(planes[bottom], axis) >= 0:
                return None
            for edge in parts(BRepTools.OuterWire_s(faces[bottom]), TopAbs_EDGE):
                key = hash(edge)
                if key not in far:
                    other = adjacent(neighbours, key, bottom)
                    if other not in planes or not parallel(planes[other], axis):
                        return None
                    if other not in bottoms:
                        if len(queue) >= 64:
                            return None
                        bottoms.add(other)
                        queue.append(other)
                perimeter.symmetric_difference_update((key,))
        if perimeter != far:
            return None
        outside = True
    slot = near(shape["width_mm"], 2 * shape["radius_mm"])
    if not outside and not slot:
        # A rectangular through window is not a flat-bottom pocket.
        return None
    used.update(walls)
    shape.update(
        depth_mm=depth,
        type="blind" if outside else "through",
        center_mm=shift(shape["center_mm"], axis, depth / 2),
    )
    return "slot" if slot else "pocket", shape


def open_slot(index, edges, topology):
    """An open channel has two opposing side walls rising to a common level.

    Both ends terminate at exterior faces. A rectangular pocket has walls
    across those ends instead, and a boss has walls extending downwards.
    """
    faces, planes, neighbours = topology
    normal = planes[index]
    curves = [BRepAdaptor_Curve(e) for e in edges]
    if any(c.GetType() != GeomAbs_Line for c in curves):
        return None
    shape = profile(curves, normal)
    if not shape or shape["length_mm"] <= shape["width_mm"] + EPS:
        return None
    sides = []
    ends_at = set()
    for edge, curve in zip(edges, curves):
        neighbour = adjacent(neighbours, hash(edge), index)
        if neighbour not in planes or abs(dot(planes[neighbour], normal)) > 1e-7:
            return None
        a, b = ends(curve)
        inward = difference(shape["center_mm"], midpoint(a, b))
        sign = dot(inward, planes[neighbour])
        if near(dist(a, b), shape["length_mm"]):
            if sign <= 0:
                return None
            wall = opposite(edge, neighbour, normal, topology)
            if not wall or wall[0] not in planes or dot(planes[wall[0]], normal) < 1 - 1e-10:
                return None
            sides.append((neighbour, wall[2], wall[3]))
        else:
            if sign >= 0:
                return None
            ends_at.add(neighbour)
    if len(sides) != 2 or len(ends_at) != 2 or not near(sides[0][1], sides[1][1]):
        return None
    for wall, depth, vertical in sides:
        if {adjacent(neighbours, k, wall) for k in vertical} != ends_at:
            return None
    shape.update(
        type="open",
        depth_mm=depth,
        axis=tuple(-x for x in normal),
        center_mm=shift(shape["center_mm"], normal, depth / 2),
    )
    return shape


def fillet(index, topology):
    faces, planes, neighbours = topology
    surface = BRepAdaptor_Surface(faces[index])
    if surface.GetType() != GeomAbs_Cylinder:
        return None
    cyl = surface.Cylinder()
    axis = cyl.Axis().Direction().Coord()
    radius = cyl.Radius()
    if radius <= EPS:
        return None
    arcs, rails = [], []
    for item in parts(faces[index], TopAbs_EDGE):
        edge = TopoDS.Edge(item)
        if BRep_Tool.Degenerated_s(edge):
            return None
        curve = BRepAdaptor_Curve(edge)
        if curve.GetType() == GeomAbs_Circle:
            circle = curve.Circle()
            if not near(circle.Radius(), radius) or not parallel(axis, circle.Axis().Direction().Coord()):
                return None
            arcs.append((circle.Location().Coord(), curve.LastParameter() - curve.FirstParameter()))
        elif curve.GetType() == GeomAbs_Line and parallel(axis, curve.Line().Direction().Coord()):
            neighbour = adjacent(neighbours, hash(edge), index)
            if neighbour not in planes:
                return None
            rails.append((ends(curve), planes[neighbour]))
        else:
            return None
    if len(arcs) != 2 or len(rails) != 2 or not near(arcs[0][1], arcs[1][1]):
        return None
    (start, sweep), (end, _) = arcs
    length = dist(start, end)
    if not EPS < sweep < tau / 2 - EPS or length <= EPS:
        return None
    dirs = []
    signs = []
    for (a, b), normal in rails:
        if dist(a, start) > dist(b, start):
            a, b = b, a
        if not near(dist(a, start), radius) or dist(difference(a, start), difference(b, end)) > EPS:
            return None
        radial = unit(difference(a, start))
        # Tangency on both sides is essential. A partial cylinder alone
        # could be an interrupted hole or one end of a slot.
        if not parallel(normal, radial):
            return None
        dirs.append(radial)
        signs.append(dot(normal, radial) > 0)
    if signs[0] != signs[1] or parallel(*dirs):
        return None
    return {
        "start_mm": start,
        "end_mm": end,
        "radials": dirs,
        "length_mm": length,
        "radius_mm": radius,
        "angle_deg": degrees(sweep),
        "type": "convex" if signs[0] else "concave",
    }


def collect(faces, planes, neighbours, body, results, deadline):
    topology = faces, planes, neighbours
    ring_faces = {}
    openings = []
    channel_floors = []
    for i in planes:
        if time.monotonic() > deadline:
            raise TimeoutError()
        outer = BRepTools.OuterWire_s(faces[i])
        for item in parts(faces[i], TopAbs_WIRE):
            wire = TopoDS.Wire(item)
            keys = frozenset(hash(e) for e in parts(wire, TopAbs_EDGE))
            if not 4 <= len(keys) <= 64:
                continue
            is_outer = wire.IsSame(outer)
            ring_faces[i, keys] = is_outer
            if not is_outer:
                openings.append((i, wire))
            elif len(keys) == 4:
                channel_floors.append((i, wire))

    def record(kind, shape):
        if sum(map(len, results.values())) >= MAX_ITEMS:
            raise OverflowError()
        results[kind].append(dict(shape, body=body))

    used = set()
    for i, wire in openings:
        if time.monotonic() > deadline:
            raise TimeoutError()
        feature = pocket(i, wire, topology, ring_faces, used)
        if feature:
            record(*feature)
    for i, wire in channel_floors:
        if time.monotonic() > deadline:
            raise TimeoutError()
        if i in used:
            continue
        edges = [TopoDS.Edge(e) for e in parts(wire, TopAbs_EDGE)]
        if len(edges) == 4:
            slot = open_slot(i, edges, topology)
            if slot:
                record("slot", slot)
    for i in range(len(faces)):
        if time.monotonic() > deadline:
            raise TimeoutError()
        if i not in planes and i not in used:
            shape = fillet(i, topology)
            if shape:
                record("fillet", shape)


def transformed(shape, rotation, offset):
    def apply(p, translate):
        return [dot(row, p) + (d if translate else 0) for row, d in zip(rotation, offset)]

    out = dict(shape)
    for name in ("center_mm", "start_mm", "end_mm", "direction", "axis"):
        if name in shape:
            out[name] = apply(shape[name], name.endswith("_mm"))
    if "radials" in shape:
        out["radials"] = [apply(v, False) for v in shape["radials"]]
    return out


def sharp_edge(f):
    # Intersection of the two tangent planes stays fixed on a radius edit.
    a, b = f["radials"]
    bisector = tuple(x + y for x, y in zip(a, b))
    factor = f["radius_mm"] / (1 + dot(a, b))
    return [shift(f[key], bisector, factor) for key in ("start_mm", "end_mm")]


def propose(a, b):
    fields = [
        k
        for k in ("length", "width", "depth", "radius")
        if k + "_mm" in a and not near(a[k + "_mm"], b[k + "_mm"])
    ]
    if "radials" in a:
        if a["type"] != b["type"]:
            return None
        u, v = sharp_edge(a)
        x, y = sharp_edge(b)
        if min(max(dist(u, x), dist(v, y)), max(dist(u, y), dist(v, x))) > EPS:
            return None
        same = all(any(dist(p, q) < EPS for p in b["radials"]) for q in a["radials"])
        if not near(a["angle_deg"], b["angle_deg"]):
            fields.append("angle")
        if not same:
            fields.append("direction")
        return (int(bool(fields)), 0.0), fields
    if not parallel(a["axis"], b["axis"]):
        return None
    if a["type"] != "through" and b["type"] != "through" and dot(a["axis"], b["axis"]) < 0:
        return None
    if a["type"] != b["type"]:
        fields.append("type")
    square = near(a["width_mm"], a["length_mm"]) or near(b["width_mm"], b["length_mm"])
    if not parallel(a["direction"], b["direction"]) and not (
        square and abs(dot(a["direction"], b["direction"])) < 1e-7
    ):
        fields.append("direction")

    def mouths(h):
        return [
            shift(h["center_mm"], h["axis"], v * h["depth_mm"])
            for v in ((-0.5, 0.5) if h["type"] == "through" else (-0.5,))
        ]

    delta = min(dist(p, q) for p in mouths(a) for q in mouths(b))
    if delta > EPS:
        if delta > min(a["width_mm"], b["width_mm"]) / 2:
            return None
        fields.append("position")
    return (int(bool(fields)), delta), fields


def inventory(tables, deadline):
    results = {name: [] for name in GROUPS}
    for faces, planes, neighbours, body in tables:
        collect(faces, planes, neighbours, body, results, deadline)
    return results


def extend(features, original, revision, rotation, offset, deadline):
    def bounded_match(a, b):
        if time.monotonic() > deadline:
            raise TimeoutError()
        return propose(a, b)

    source = inventory(original, deadline)
    target = inventory(revision, deadline) if revision is not None else None
    extra = {}
    for name in GROUPS:
        key = name + "s"
        extra[key] = source[name]
        if target is not None:
            aligned = [transformed(item, rotation, offset) for item in target[name]]
            extra["before_" + key] = source[name]
            extra[key] = aligned
            extra[name + "_changes"] = changes(source[name], aligned, bounded_match)
    # Never evict the v1 bore and chamfer report to fit optional additions.
    candidate = dict(features, **extra, machining_status="ok")
    if len(json.dumps(candidate, separators=(",", ":"), allow_nan=False)) > MAX_RESULT:
        raise OverflowError()
    return candidate
