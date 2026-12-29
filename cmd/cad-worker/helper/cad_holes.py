"""Bounded recognition of straight cylindrical bores in placed STEP solids."""
import json
import mmap
import os
import signal
import time
from collections import defaultdict
from math import dist, isclose, isfinite, pi, tau

from OCP.BRepAdaptor import BRepAdaptor_Curve, BRepAdaptor_Surface
from OCP.BRepGProp import BRepGProp
from OCP.BRepTools import BRepTools
from OCP.GProp import GProp_GProps
from OCP.GeomAbs import GeomAbs_Circle, GeomAbs_Cylinder, GeomAbs_Plane
from OCP.TopAbs import TopAbs_EDGE, TopAbs_FACE, TopAbs_FORWARD, TopAbs_REVERSED, TopAbs_SOLID
from OCP.TopExp import TopExp_Explorer
from OCP.TopoDS import TopoDS

EPS = 1e-5  # mm
MAX_HOLES = 256
MAX_FACES = 25000
MAX_EDGES = 150000


def parts(shape, kind):
    it = TopExp_Explorer(shape, kind)
    while it.More():
        yield it.Current()
        it.Next()


def dot(a, b):
    return sum(x*y for x, y in zip(a, b))


def difference(a, b):
    return tuple(x-y for x, y in zip(a, b))


def parallel(a, b):
    return abs(dot(a, b)) > 1-1e-10


def on_axis(a, b, direction):
    delta = difference(a, b)
    length = dot(delta, direction)
    return sum((x-length*d)**2 for x, d in zip(delta, direction)) <= EPS**2


def same_wall(a, b):
    radius, origin, axis = a
    return (abs(radius-b[0]) <= EPS and parallel(axis, b[2])
            and on_axis(origin, b[1], axis))


def rim_type(face, edge, axis, radius, cache):
    """An entrance is an inner wire. Only a full planar disk closes a bore."""
    key = hash(face)
    if key not in cache:
        surface = BRepAdaptor_Surface(face)
        if surface.GetType() != GeomAbs_Plane:
            return None
        normal = surface.Plane().Axis().Direction().Coord()
        outer = {hash(e) for e in parts(BRepTools.OuterWire_s(face), TopAbs_EDGE)}
        cache[key] = (normal, outer)
    normal, outer = cache[key]
    if not parallel(normal, axis):
        return None
    if hash(edge) not in outer:
        return "open"
    props = GProp_GProps()
    BRepGProp.SurfaceProperties_s(face, props)
    if isclose(props.Mass(), pi*radius**2, rel_tol=1e-7):
        return "base"
    return None


def bore(group, walls, borders, neighbours, faces, body, cache):
    radius, origin, axis = walls[group[0]]
    rings = []
    for index in group:
        for edge in borders[index]:
            adjacent = neighbours[hash(edge)]
            if len(adjacent) != 2:
                return None
            other = adjacent[1] if adjacent[0] == index else adjacent[0]
            if other in walls and same_wall(walls[index], walls[other]):
                # This includes the seam edge used twice on a single face.
                continue
            curve = BRepAdaptor_Curve(edge)
            if curve.GetType() != GeomAbs_Circle:
                return None
            circle = curve.Circle()
            centre = circle.Location().Coord()
            if (abs(circle.Radius()-radius) > EPS or not on_axis(centre, origin, axis)
                    or not parallel(circle.Axis().Direction().Coord(), axis)):
                return None
            kind = rim_type(faces[other], edge, axis, radius, cache)
            if kind is None:
                return None
            ring = next((r for r in rings if dist(r[0], centre) <= EPS), None)
            if ring is None:
                if len(rings) == 2:
                    return None
                ring = [centre, kind, 0.0]
                rings.append(ring)
            if ring[1] != kind:
                return None
            ring[2] += curve.LastParameter()-curve.FirstParameter()
    if len(rings) != 2 or any(abs(r[2]-tau) > 1e-6 for r in rings):
        return None
    start, end = rings
    if start[1] != "open":
        start, end = end, start
    if start[1] != "open":
        return None
    # Both directions are equivalent for a through hole. Canonicalize it so
    # exporters reversing the STEP cylinder do not create a spurious change.
    major = max(range(3), key=lambda i: abs(axis[i]))
    if end[1] == "open" and start[0][major] > end[0][major]:
        start, end = end, start
    depth = dist(start[0], end[0])
    if depth <= EPS or not all(isfinite(x) for x in (*start[0], *end[0], radius, depth)):
        return None
    return {
        "body": body, "type": "through" if end[1] == "open" else "blind",
        "diameter_mm": radius*2, "depth_mm": depth,
        "start_mm": start[0], "end_mm": end[0],
        "axis": tuple(d/depth for d in difference(end[0], start[0])),
    }


def solid_holes(solid, body, remaining):
    faces, walls, borders, neighbours = [], {}, {}, defaultdict(list)
    for i, item in enumerate(parts(solid, TopAbs_FACE)):
        remaining[0] -= 1
        if remaining[0] < 0:
            raise OverflowError()
        face = TopoDS.Face(item)
        faces.append(face)
        surface = BRepAdaptor_Surface(face)
        if surface.GetType() == GeomAbs_Cylinder:
            cyl = surface.Cylinder()
            # A reflection reverses the surface frame as well as the face
            # orientation. The wall normal must point towards the axis.
            inward = TopAbs_REVERSED if cyl.Position().Direct() else TopAbs_FORWARD
            if face.Orientation() == inward and cyl.Radius() > EPS:
                walls[i] = (cyl.Radius(), cyl.Location().Coord(), cyl.Axis().Direction().Coord())
                borders[i] = []
    if not walls:
        return
    for i, face in enumerate(faces):
        for edge in parts(face, TopAbs_EDGE):
            remaining[1] -= 1
            if remaining[1] < 0:
                raise OverflowError()
            neighbours[hash(edge)].append(i)
            if i in walls:
                borders[i].append(TopoDS.Edge(edge))
    # STEP commonly splits a complete cylinder into two semicircular faces.
    # Join only topological neighbours on the same analytic surface.
    seen, cache = set(), {}
    for i in walls:
        if i in seen:
            continue
        group = [i]
        seen.add(i)
        for index in group:
            for edge in borders[index]:
                links = neighbours[hash(edge)]
                if len(links) != 2:
                    continue
                for other in links:
                    if other in walls and other not in seen and same_wall(walls[i], walls[other]):
                        seen.add(other)
                        group.append(other)
        hole = bore(group, walls, borders, neighbours, faces, body, cache)
        if hole:
            yield hole


def detect(solids):
    holes = []
    remaining = [MAX_FACES, MAX_EDGES]
    for body, solid in enumerate(solids, 1):
        if body > 512:
            raise OverflowError()
        for hole in solid_holes(solid, body, remaining):
            if len(holes) >= MAX_HOLES:
                raise OverflowError()
            holes.append(hole)
    return sorted(holes, key=lambda h: (h["body"], h["start_mm"], h["diameter_mm"]))


def transform(hole, rotation, offset):
    result = hole.copy()
    for key in ("start_mm", "end_mm", "axis"):
        result[key] = [dot(row, hole[key]) + (0 if key == "axis" else delta)
                       for row, delta in zip(rotation, offset)]
    return result


def possible_change(a, b):
    if not parallel(a["axis"], b["axis"]):
        return None
    x, y = a["start_mm"], a["end_mm"]
    u, v = b["start_mm"], b["end_mm"]
    if dot(a["axis"], b["axis"]) < 0:
        u, v = v, u
    same_diameter = abs(a["diameter_mm"]-b["diameter_mm"]) <= EPS
    same_depth = abs(a["depth_mm"]-b["depth_mm"]) <= EPS
    same_type = a["type"] == b["type"]
    same_start, same_end = dist(x, u) <= EPS, dist(y, v) <= EPS
    if same_start or same_end:
        fields = [name for name, equal in (("diameter", same_diameter), ("depth", same_depth),
                                             ("type", same_type)) if not equal]
        tilted = not on_axis(u, v, a["axis"])
        reversed_blind = same_type and a["type"] == "blind" and dot(a["axis"], b["axis"]) < 0
        if tilted or reversed_blind or (not fields and not (same_start and same_end)):
            fields.append("direction")
        return (0 if not fields else 1, 0.0), fields
    # A move is only inferred for like-for-like parallel bores close together.
    distance = max(dist(x, u), dist(y, v))
    if same_type and same_depth and same_diameter and distance <= a["diameter_mm"]:
        if a["type"] == "blind" and dot(a["axis"], b["axis"]) < 0:
            return None
        return (2, distance), ["position"]
    return None


def changes(before, after):
    # A tie is ambiguous. Leave both sides unpaired instead of assigning a
    # modification by STEP order or by an assembly-local body index.
    # Cancel exact matches as a multiset, including coincident copies. Only
    # unmatched occurrences participate in the heuristic modification pass.
    same_left, same_right = set(), set()
    for i, a in enumerate(before):
        for j, b in enumerate(after):
            if j in same_right:
                continue
            proposal = possible_change(a, b)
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
            proposal = possible_change(a, b)
            if proposal is not None:
                score, fields = proposal
                left[i].append((score, j, fields))
                right[j].append((score, i, fields))

    def best(items):
        if not items:
            return None
        items.sort()
        if len(items) > 1 and items[0][0][0] == items[1][0][0] and abs(items[0][0][1]-items[1][0][1]) <= EPS:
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
        holes = detect(solids)
        features = {"version": 1, "status": "ok", "holes": holes}
        if revision is not None:
            new = [transform(h, rotation, offset) for h in detect(revision)]
            features.update(before=holes, holes=new, changes=changes(holes, new))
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
                budget = min(budget, int(cutoff)/1000 - time.time())
            if budget <= 0:
                return
            self.deadline = time.monotonic() + budget
            self.buffer = mmap.mmap(-1, MAX_RESULT+4, flags=mmap.MAP_SHARED)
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
                            return json.loads(self.buffer[4:4+size])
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
