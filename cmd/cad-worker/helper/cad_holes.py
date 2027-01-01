"""Recognize machined features on placed STEP solids."""

import json
import mmap
import os
import signal
import time
from collections import defaultdict
from math import atan2, degrees, dist, isclose, isfinite, pi, tan, tau
from typing import NamedTuple

from OCP.BRep import BRep_Tool

from OCP.BRepAdaptor import BRepAdaptor_Curve, BRepAdaptor_Surface
from OCP.BRepGProp import BRepGProp
from OCP.BRepTools import BRepTools
from OCP.GProp import GProp_GProps
from OCP.GeomAbs import GeomAbs_Circle, GeomAbs_Cone, GeomAbs_Cylinder, GeomAbs_Line, GeomAbs_Plane
from OCP.TopAbs import TopAbs_EDGE, TopAbs_FACE, TopAbs_FORWARD, TopAbs_REVERSED, TopAbs_SOLID
from OCP.TopExp import TopExp_Explorer
from OCP.TopoDS import TopoDS

EPS = 1e-5  # mm
MAX_HOLES = 256
MAX_CHAMFERS = 256
MAX_FACES = 25000
MAX_EDGES = 150000


def parts(shape, kind):
    it = TopExp_Explorer(shape, kind)
    while it.More():
        yield it.Current()
        it.Next()


def dot(a, b):
    return sum(x * y for x, y in zip(a, b))


def difference(a, b):
    return tuple(x - y for x, y in zip(a, b))


def parallel(a, b):
    return abs(dot(a, b)) > 1 - 1e-10


def on_axis(a, b, direction):
    delta = difference(a, b)
    length = dot(delta, direction)
    return sum((x - length * d) ** 2 for x, d in zip(delta, direction)) <= EPS**2


class Rim(NamedTuple):
    centre: tuple
    radius: float
    edges: frozenset
    links: frozenset


def same_surface(a, b):
    # Radius zero denotes an analytic cone with its apex as the origin.
    if a[0] == 0 or b[0] == 0:
        return a[0] == b[0] and dist(a[1], b[1]) <= EPS and parallel(a[2], b[2]) and abs(a[3] - b[3]) <= 1e-8
    return abs(a[0] - b[0]) <= EPS and parallel(a[2], b[2]) and on_axis(a[1], b[1], a[2])


def surface_rims(group, walls, borders, neighbours):
    radius, origin, axis, angle = walls[group[0]]
    arcs = []
    tip = False
    for index in group:
        for edge in borders[index]:
            if BRep_Tool.Degenerated_s(edge):
                if radius:
                    return None
                tip = True
                continue
            key = hash(edge)
            adjacent = neighbours[key]
            if len(adjacent) != 2:
                return None
            other = adjacent[1] if adjacent[0] == index else adjacent[0]
            if other in walls and same_surface(walls[group[0]], walls[other]):
                continue
            curve = BRepAdaptor_Curve(edge)
            if curve.GetType() != GeomAbs_Circle:
                return None
            circle = curve.Circle()
            centre = circle.Location().Coord()
            expected = radius or dist(centre, origin) * tan(angle)
            if (
                not isclose(circle.Radius(), expected, abs_tol=EPS)
                or not on_axis(centre, origin, axis)
                or not parallel(circle.Axis().Direction().Coord(), axis)
            ):
                return None
            ring = next((r for r in arcs if dist(r[0], centre) <= EPS), None)
            if ring is None:
                if len(arcs) == 2:
                    return None
                ring = [centre, circle.Radius(), set(), set(), 0.0]
                arcs.append(ring)
            ring[2].add(key)
            ring[3].add(other)
            ring[4] += curve.LastParameter() - curve.FirstParameter()
    if any(abs(r[4] - tau) > 1e-6 for r in arcs):
        return None
    rims = [Rim(c, r, frozenset(edges), frozenset(links)) for c, r, edges, links, _ in arcs]
    if tip:
        rims.append(Rim(origin, 0.0, frozenset(), frozenset()))
    if len(rims) != 2 or dist(rims[0].centre, rims[1].centre) <= EPS:
        return None
    return rims


def sections(walls, borders, neighbours):
    # Follow actual seam edges across STEP exporters' split cylinder and
    # cone faces. Unrelated coaxial bodies never share a section.
    cylinders, cones, steps = [], {}, {}
    seen = set()
    for i in walls:
        if i in seen:
            continue
        group = [i]
        seen.add(i)
        for index in group:
            for edge in borders[index]:
                links = neighbours[hash(edge)]
                if len(links) == 2:
                    for other in links:
                        if other in walls and other not in seen and same_surface(walls[i], walls[other]):
                            seen.add(other)
                            group.append(other)
        rings = surface_rims(group, walls, borders, neighbours)
        if rings is None:
            continue
        if walls[i][0]:
            cylinders.append(rings)
            for a, b in (rings, reversed(rings)):
                steps[a.edges] = (a, b)
        else:
            small, large = sorted(rings, key=lambda r: r.radius)
            if small.radius == 0:
                cones[large.edges] = (small, "drill_point")
            elif large.radius > small.radius + EPS:
                cones[small.edges] = (large, "countersink")
    return cylinders, cones, steps


def plane_end(rim, axis, planes, faces, cache):
    if len(rim.links) != 1:
        return None
    i = next(iter(rim.links))
    if i not in planes or not parallel(planes[i], axis):
        return None
    if i not in cache:
        cache[i] = frozenset(hash(e) for e in parts(BRepTools.OuterWire_s(faces[i]), TopAbs_EDGE))
    return i, cache[i]


def extension(rim, axis, cones, steps, planes, faces, cache, remaining=4):
    """Walk from a pilot cylinder outwards to an opening or closed bottom."""
    cone = cones.get(rim.edges)
    if cone:
        outer, kind = cone
        depth = dot(difference(outer.centre, rim.centre), axis)
        if depth <= EPS:
            return None
        if remaining == 0:
            return None
        section = {
            "kind": kind,
            "diameter_mm": outer.radius * 2,
            "depth_mm": depth,
            "angle_deg": 2 * degrees(atan2(abs(outer.radius - rim.radius), depth)),
        }
        if kind == "drill_point":
            return False, [section]
        # Follow the large rim onto its plane. That plane may be the
        # shoulder of a wider cylinder rather than an exterior opening.
        entrance = extension(outer, axis, cones, steps, planes, faces, cache, remaining - 1)
        if not entrance or not entrance[0]:
            return None
        return True, [section, *entrance[1]]

    end = plane_end(rim, axis, planes, faces, cache)
    if end is None:
        return None
    i, outer = end
    if outer == rim.edges:
        # Only a complete disk is a flat bottom. In particular the annular
        # shoulder of a counterbore is not a second blind hole.
        props = GProp_GProps()
        BRepGProp.SurfaceProperties_s(faces[i], props)
        if isclose(props.Mass(), pi * rim.radius**2, rel_tol=1e-7):
            return False, []
        return None
    if rim.edges & outer:
        return None
    if outer not in steps:
        return True, []
    shoulder, mouth = steps[outer]
    if not (
        on_axis(shoulder.centre, mouth.centre, axis)
        and dist(rim.centre, shoulder.centre) <= EPS
        and shoulder.radius > rim.radius + EPS
    ):
        # A separate, non-concentric opening on this plane.
        return True, []
    depth = dot(difference(mouth.centre, shoulder.centre), axis)
    if remaining == 0 or depth <= EPS:
        return None
    props = GProp_GProps()
    BRepGProp.SurfaceProperties_s(faces[i], props)
    if not isclose(props.Mass(), pi * (shoulder.radius**2 - rim.radius**2), rel_tol=1e-7):
        return None
    entrance = extension(mouth, axis, cones, steps, planes, faces, cache, remaining - 1)
    if not entrance or not entrance[0]:
        return None
    return True, [
        {"kind": "counterbore", "diameter_mm": shoulder.radius * 2, "depth_mm": depth},
        *entrance[1],
    ]


def bore(rings, cones, steps, planes, faces, cache, body):
    start, end = rings
    depth = dist(start.centre, end.centre)
    axis = tuple(x / depth for x in difference(end.centre, start.centre))
    first = extension(start, tuple(-x for x in axis), cones, steps, planes, faces, cache)
    last = extension(end, axis, cones, steps, planes, faces, cache)
    if first is None or last is None or not (first[0] or last[0]):
        return None
    major = max(range(3), key=lambda i: abs(axis[i]))
    if not first[0] or (last[0] and axis[major] < 0):
        start, end, first, last = end, start, last, first
        axis = tuple(-x for x in axis)
    if not all(isfinite(x) for x in (*start.centre, *end.centre, start.radius, depth)):
        return None
    result = {
        "body": body,
        "type": "through" if last[0] else "blind",
        "diameter_mm": start.radius * 2,
        "depth_mm": depth,
        "start_mm": start.centre,
        "end_mm": end.centre,
        "axis": axis,
    }
    profile = [
        dict(section, side=side)
        for side, parts_at_end in (("start", first[1]), ("end", last[1]))
        for section in parts_at_end
    ]
    if profile:
        result.update(profile=profile, total_depth_mm=depth + sum(p["depth_mm"] for p in profile))
    return result


def bevel(index, planes, edges, neighbours, body):
    """A rectangular strip truncating the convex corner of perpendicular planes."""
    # End caps may be triangles or larger faces. Test the two long edges.
    lines = []
    for edge in edges:
        links = neighbours[hash(edge)]
        if len(links) != 2 or BRep_Tool.Degenerated_s(edge):
            return None
        curve = BRepAdaptor_Curve(edge)
        if curve.GetType() != GeomAbs_Line:
            return None
        a = curve.Value(curve.FirstParameter()).Coord()
        b = curve.Value(curve.LastParameter()).Coord()
        lines.append((dist(a, b), a, b, links[1] if links[0] == index else links[0]))
    lines.sort(reverse=True)
    (length, a, b, i), (other, c, d, j) = lines[:2]
    width, narrow = lines[2][0], lines[3][0]
    if (
        not isclose(length, other, abs_tol=EPS)
        or not isclose(width, narrow, abs_tol=EPS)
        or width <= EPS
        or length < 2 * width
        or i not in planes
        or j not in planes
    ):
        return None
    if dist(a, c) > dist(a, d):
        c, d = d, c
    if (
        not isclose(dist(a, c), width, abs_tol=EPS)
        or not isclose(dist(b, d), width, abs_tol=EPS)
        or abs(dot(difference(a, b), difference(c, a))) > EPS * length
    ):
        return None
    na, nb, n = planes[i], planes[j], planes[index]
    if abs(dot(na, nb)) > 1e-7 or min(dot(na, n), dot(nb, n)) <= 0:
        return None
    leg_a = dot(difference(c, a), nb)
    leg_b = dot(difference(a, c), na)
    if min(leg_a, leg_b) <= EPS:
        return None
    # Project the two border lines back to their untrimmed edge.
    sharp = [tuple(x + leg_a * v for x, v in zip(p, nb)) for p in (a, b)]
    legs = sorted((leg_a, leg_b))
    return {
        "body": body,
        "edge_mm": sharp,
        "corners_mm": [a, b, d, c],
        "length_mm": length,
        "setbacks_mm": legs,
        "angle_deg": degrees(atan2(*legs)),
    }


def solid_holes(solid, body, remaining, chamfers=None, topology=None):
    faces, walls, planes, borders, neighbours = [], {}, {}, {}, defaultdict(list)
    for i, item in enumerate(parts(solid, TopAbs_FACE)):
        remaining[0] -= 1
        if remaining[0] < 0:
            raise OverflowError()
        face = TopoDS.Face(item)
        faces.append(face)
        surface = BRepAdaptor_Surface(face)
        kind = surface.GetType()
        if kind == GeomAbs_Plane:
            plane = surface.Plane()
            normal = plane.Axis().Direction().Coord()
            if (face.Orientation() == TopAbs_REVERSED) == plane.Position().Direct():
                normal = tuple(-x for x in normal)
            planes[i] = normal
        if kind in (GeomAbs_Cylinder, GeomAbs_Cone):
            wall = surface.Cylinder() if kind == GeomAbs_Cylinder else surface.Cone()
            inward = TopAbs_REVERSED if wall.Position().Direct() else TopAbs_FORWARD
            if face.Orientation() == inward:
                direction = wall.Axis().Direction().Coord()
                if kind == GeomAbs_Cone:
                    walls[i] = (0, wall.Apex().Coord(), direction, abs(wall.SemiAngle()))
                elif wall.Radius() > EPS:
                    walls[i] = (wall.Radius(), wall.Location().Coord(), direction, 0)
    if not walls and chamfers is None:
        return
    for i, face in enumerate(faces):
        edges = []
        for edge in parts(face, TopAbs_EDGE):
            remaining[1] -= 1
            if remaining[1] < 0:
                raise OverflowError()
            neighbours[hash(edge)].append(i)
            if i in walls or (chamfers is not None and i in planes and len(edges) < 5):
                edges.append(TopoDS.Edge(edge))
        borders[i] = edges
    if topology is not None:
        topology.append((faces, planes, neighbours, body))
    if chamfers is not None:
        for i in planes:
            if len(borders[i]) == 4:
                strip = bevel(i, planes, borders[i], neighbours, body)
                if strip:
                    if len(chamfers) >= MAX_CHAMFERS:
                        raise OverflowError()
                    chamfers.append(strip)
    cylinders, cones, steps = sections(walls, borders, neighbours)
    cache = {}
    for rings in cylinders:
        hole = bore(rings, cones, steps, planes, faces, cache, body)
        if hole:
            yield hole


def detect(solids, chamfers=None, topology=None, *, max_solids=512):
    holes = []
    remaining = [MAX_FACES, MAX_EDGES]
    for body, solid in enumerate(solids, 1):
        if body > max_solids:
            raise OverflowError()
        for hole in solid_holes(solid, body, remaining, chamfers, topology):
            if len(holes) >= MAX_HOLES:
                raise OverflowError()
            holes.append(hole)
    return sorted(holes, key=lambda h: (h["body"], h["start_mm"], h["diameter_mm"]))


def transform(hole, rotation, offset):
    result = hole.copy()
    for key in ("start_mm", "end_mm", "axis"):
        result[key] = [
            dot(row, hole[key]) + (0 if key == "axis" else delta) for row, delta in zip(rotation, offset)
        ]
    return result


def full_span(hole):
    ends = []
    for side, sign in (("start", -1), ("end", 1)):
        extension_mm = sum(p["depth_mm"] for p in hole.get("profile", ()) if p["side"] == side)
        ends.append(tuple(x + sign * extension_mm * d for x, d in zip(hole[side + "_mm"], hole["axis"])))
    return ends


def same_profile(a, b, flipped):
    for side in ("start", "end"):
        other = ("start" if side == "end" else "end") if flipped else side
        left = [p for p in a.get("profile", ()) if p["side"] == side]
        right = [p for p in b.get("profile", ()) if p["side"] == other]
        if len(left) != len(right):
            return False
        for first, second in zip(left, right):
            if first["kind"] != second["kind"]:
                return False
            if any(
                abs(first.get(k, 0) - second.get(k, 0)) > EPS
                for k in ("diameter_mm", "depth_mm", "angle_deg")
            ):
                return False
    return True


def possible_change(a, b):
    if not parallel(a["axis"], b["axis"]):
        return None
    x, y = a["start_mm"], a["end_mm"]
    u, v = b["start_mm"], b["end_mm"]
    flipped = dot(a["axis"], b["axis"]) < 0
    if flipped:
        u, v = v, u
    same_diameter = abs(a["diameter_mm"] - b["diameter_mm"]) <= EPS
    same_depth = abs(a["depth_mm"] - b["depth_mm"]) <= EPS
    same_type = a["type"] == b["type"]
    same_start, same_end = dist(x, u) <= EPS, dist(y, v) <= EPS
    profile_change = not same_profile(a, b, flipped)
    # Cutting both rims short can leave neither pilot endpoint in place.
    same_mouth = False
    if profile_change:
        sa, ea = full_span(a)
        sb, eb = full_span(b)
        if flipped:
            sb, eb = eb, sb
        same_mouth = dist(sa, sb) <= EPS or dist(ea, eb) <= EPS
    if same_start or same_end or same_mouth:
        fields = [
            name
            for name, equal in (("diameter", same_diameter), ("depth", same_depth), ("type", same_type))
            if not equal
        ]
        # Opposite shoulders may change depth by equal and opposite amounts.
        # Both pilot endpoints translate together while the mouths stay fixed.
        if not same_start and not same_end and same_depth and dist(difference(u, x), difference(v, y)) <= EPS:
            fields.append("position")
        if profile_change:
            fields.append("profile")
        tilted = not on_axis(u, v, a["axis"])
        reversed_blind = same_type and a["type"] == "blind" and flipped
        if tilted or reversed_blind or (not fields and not (same_start and same_end)):
            fields.append("direction")
        return (0 if not fields else 1, 0.0), fields
    distance = max(dist(x, u), dist(y, v))
    if same_type and same_depth and same_diameter and distance <= a["diameter_mm"]:
        if a["type"] == "blind" and flipped:
            return None
        return (2, distance), ["position", "profile"] if profile_change else ["position"]
    return None


def transform_bevel(strip, rotation, offset):
    result = strip.copy()
    for key in ("edge_mm", "corners_mm"):
        result[key] = [
            [dot(row, point) + delta for row, delta in zip(rotation, offset)] for point in strip[key]
        ]
    return result


def bevel_change(a, b):
    x, y = a["edge_mm"]
    u, v = b["edge_mm"]
    if min(max(dist(x, u), dist(y, v)), max(dist(x, v), dist(y, u))) > EPS:
        return None
    if all(any(dist(p, q) <= EPS for q in b["corners_mm"]) for p in a["corners_mm"]):
        return (0, 0.0), []
    return (1, 0.0), ["geometry"]


def changes(before, after, propose=possible_change):
    # A tie is ambiguous. Leave both sides unpaired instead of assigning a
    # modification by STEP order or by an assembly-local body index.
    # Cancel exact matches as a multiset, including coincident copies. Only
    # unmatched occurrences participate in the heuristic modification pass.
    same_left, same_right = set(), set()
    for i, a in enumerate(before):
        for j, b in enumerate(after):
            if j in same_right:
                continue
            proposal = propose(a, b)
            if proposal is not None and not proposal[1]:
                same_left.add(i)
                same_right.add(j)
                break
    left, right = defaultdict(list), defaultdict(list)
    for i, a in enumerate(before):
        if i in same_left:
            continue
        for j, b in enumerate(after):
            if j in same_right:
                continue
            proposal = propose(a, b)
            if proposal is not None:
                score, fields = proposal
                left[i].append((score, j, fields))
                right[j].append((score, i, fields))

    def best(items):
        if not items:
            return None
        items.sort()
        if (
            len(items) > 1
            and items[0][0][0] == items[1][0][0]
            and abs(items[0][0][1] - items[1][0][1]) <= EPS
        ):
            return None
        return items[0][1:]

    reverse = {j: best(items) for j, items in right.items()}
    result, paired = [], same_right
    for i in range(len(before)):
        if i in same_left:
            continue
        candidate = best(left[i])
        if candidate is not None:
            j, fields = candidate
            if reverse[j] is not None and reverse[j][0] == i:
                paired.add(j)
                if fields:
                    result.append({"before": i, "after": j, "fields": fields})
                continue
        result.append({"before": i, "after": None, "fields": ["removed"]})
    for j in range(len(after)):
        if j not in paired:
            result.append({"before": None, "after": j, "fields": ["added"]})
    return result


def analyse_model(shape):
    return analyse(parts(shape, TopAbs_SOLID))


def analyse(solids, revision=None, rotation=None, offset=None):
    """Optional metadata must not turn a successful export into a failed job."""
    try:
        deadline = time.monotonic() + ANALYSIS_SECONDS * 0.75
        original = []
        revised = None
        chamfers = []
        holes = detect(solids, chamfers, original)
        features = {"version": 1, "status": "ok", "holes": holes, "chamfers": chamfers}
        if revision is not None:
            bevels = []
            revised = []
            new = [transform(h, rotation, offset) for h in detect(revision, bevels, revised)]
            aligned = [transform_bevel(c, rotation, offset) for c in bevels]
            # Keep the v1 fields vocabulary intact for old readers. A change
            # of cone angle alone may leave the pilot dimensions unchanged.
            base_changes, profile_changes = [], []
            for change in changes(holes, new):
                if "profile" in change["fields"]:
                    profile_changes.append({"before": change["before"], "after": change["after"]})
                    change["fields"].remove("profile")
                if change["fields"]:
                    base_changes.append(change)
            features.update(
                before=holes,
                holes=new,
                changes=base_changes,
                profile_changes=profile_changes,
                before_chamfers=chamfers,
                chamfers=aligned,
                chamfer_changes=changes(chamfers, aligned, bevel_change),
            )
        try:
            import cad_recesses

            return cad_recesses.extend(features, original, revised, rotation, offset, deadline)
        except OverflowError:
            features["machining_status"] = "limit"
        except Exception:
            features["machining_status"] = "unavailable"
        if len(json.dumps(features, separators=(",", ":"))) > MAX_RESULT:
            features.pop("machining_status", None)
        return features
    except OverflowError:
        return {"version": 1, "status": "limit"}
    except Exception:
        return {"version": 1, "status": "unavailable"}


# Keep the optional native work out of the mandatory export process. The
# reader inherits the existing Landlock sandbox and a copy-on-write B-rep.
# Start before the OCCT meshing and VTK thread pools, as in measuring_solids.
ANALYSIS_SECONDS = 2.0
MAX_RESULT = 256 << 10


class HoleTask:
    def __init__(self, work):
        self.pid = None
        self.buffer = None
        self.deadline = 0
        try:
            budget = ANALYSIS_SECONDS
            cutoff = os.getenv("CAD_HOLE_CUTOFF_MS")
            if cutoff is not None:
                budget = min(budget, int(cutoff) / 1000 - time.time())
            if budget <= 0:
                return
            self.deadline = time.monotonic() + budget
            self.buffer = mmap.mmap(-1, MAX_RESULT + 4, flags=mmap.MAP_SHARED)
            self.pid = os.fork()
        except (MemoryError, ValueError, OSError):
            self.close()
            return
        if not self.pid:
            # A Python signal handler alone cannot interrupt a stuck OCCT call.
            try:
                signal.signal(signal.SIGALRM, signal.SIG_DFL)
                signal.setitimer(signal.ITIMER_REAL, budget)
                raw = json.dumps(work(), separators=(",", ":"), allow_nan=False).encode("ascii")
                if len(raw) <= MAX_RESULT:
                    self.buffer.write(len(raw).to_bytes(4, "little") + raw)
                    os._exit(0)
            except BaseException:
                pass
            os._exit(1)

    def result(self):
        try:
            while self.pid:
                pid, status = os.waitpid(self.pid, os.WNOHANG)
                if pid:
                    self.pid = None
                    if status == 0:
                        size = int.from_bytes(self.buffer[:4], "little")
                        if 0 < size <= MAX_RESULT:
                            return json.loads(self.buffer[4 : 4 + size])
                    break
                left = self.deadline - time.monotonic()
                if left <= 0:
                    break
                time.sleep(min(left, 0.005))
        except (OSError, ValueError):
            pass
        finally:
            self.close()
        return {"version": 1, "status": "unavailable"}

    def close(self):
        if self.pid:
            try:
                os.kill(self.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            try:
                os.waitpid(self.pid, 0)
            except ChildProcessError:
                pass
            self.pid = None
        if self.buffer is not None:
            self.buffer.close()
            self.buffer = None
