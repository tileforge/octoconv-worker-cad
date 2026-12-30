"""Occurrence-based STEP assembly inventory. Run only in a bounded reader."""

from collections import defaultdict
import hashlib
import json
import math
import re
import unicodedata

from OCP.BRep import BRep_Tool
from OCP.BRepCheck import BRepCheck_Analyzer
from OCP.BRepGProp import BRepGProp
from OCP.GProp import GProp_GProps
from OCP.STEPCAFControl import STEPCAFControl_Reader
from OCP.TCollection import TCollection_AsciiString, TCollection_ExtendedString
from OCP.TDataStd import TDataStd_Name, TDataStd_TreeNode
from OCP.TDF import TDF_Label, TDF_Tool
from OCP.TDocStd import TDocStd_Document
from OCP.TopAbs import TopAbs_SOLID, TopAbs_SHELL, TopAbs_FACE
from OCP.TopExp import TopExp_Explorer
from OCP.TopLoc import TopLoc_Location
from OCP.XCAFDoc import XCAFDoc, XCAFDoc_DocumentTool, XCAFDoc_Material, XCAFDoc_MaterialTool
from OCP.collections import Sequence_TDF_Label

MAX_OCCURRENCES = 1024
MAX_SOLIDS = 512
MAX_DEPTH = 32


def text(value):
    if not value:
        return None
    value = unicodedata.normalize("NFC", value)
    value = "".join(c for c in value if unicodedata.category(c) not in ("Cc", "Cf", "Cs")).strip()
    if len(value) > 256:
        raise OverflowError()
    return value or None


def entry(label):
    key = TCollection_AsciiString()
    TDF_Tool.Entry_s(label, key)
    return key.ToCString()


def name(label):
    attr = TDataStd_Name()
    if not label.IsAttribute(attr.GetID_s()) or not label.FindAttribute(attr.GetID_s(), attr):
        return None
    label_text = text(attr.Get().ToExtString())
    return None if re.fullmatch(r"=>\[[0-9:]+\]", label_text or "") else label_text


def product(tool, label):
    props = tool.GetNamedProperties(label, False)

    def prop(key):
        k = TCollection_ExtendedString(key)
        return text(props.GetString(k).ToExtString()) if props and props.HasString(k) else None

    return prop("ProductID"), prop("ProductName") or name(label)


def material(label):
    guid = XCAFDoc.MaterialRefGUID_s()
    if not label.IsAttribute(guid):
        return None
    link = TDataStd_TreeNode()
    record = XCAFDoc_Material()
    if not (
        label.FindAttribute(guid, link)
        and link.HasFather()
        and link.Father().Label().FindAttribute(record.GetID_s(), record)
    ):
        return None, None
    title = record.GetName()
    # XDE normalizes STEP density to grams per cubic millimetre.
    density = XCAFDoc_MaterialTool.GetDensityForShape_s(label)
    kg_m3 = density * 1e6
    return (text(title.ToCString()) if title else None, kg_m3 if math.isfinite(kg_m3) and kg_m3 > 0 else None)


def measurements(solid, geometry):
    """Use invariant measurements only for anonymous, single-solid parts.

    Quantization allows for small STEP export errors. This is a heuristic,
    never a substitute for an explicit article number or exact CAD Diff.
    """
    if not BRepCheck_Analyzer(solid).IsValid():
        return None, None
    shells = TopExp_Explorer(solid, TopAbs_SHELL)
    if not shells.More():
        return None, None
    while shells.More():
        if not BRep_Tool.IsClosed_s(shells.Current()):
            return None, None
        shells.Next()
    props = GProp_GProps()
    BRepGProp.VolumeProperties_s(solid, props, 1e-8, True)
    v = props.Mass()
    if not math.isfinite(v) or v <= 0:
        return None, None
    if not geometry:
        return v, None

    def digits(x):
        return format(x, ".6g")

    signature = [digits(v), *map(digits, sorted(props.PrincipalProperties().Moments()))]
    center = props.CentreOfMass()
    faces = TopExp_Explorer(solid, TopAbs_FACE)
    sections = []
    while faces.More():
        if len(sections) >= 2048:
            return v, None
        face = GProp_GProps()
        BRepGProp.SurfaceProperties_s(faces.Current(), face)
        distance = center.Distance(face.CentreOfMass())
        sections.append((digits(face.Mass()), digits(distance if distance > 1e-5 else 0)))
        faces.Next()
    signature.append(sorted(sections))
    return v, hashlib.sha256(json.dumps(signature).encode("ascii")).hexdigest()


def named_product(tool, label):
    number, title = product(tool, label)

    def useful(value):
        return None if re.fullmatch(r"Open CASCADE STEP translator [0-9.]+ [0-9.]+", value or "") else value

    return useful(number), useful(title)


def solids(shape):
    it = TopExp_Explorer(shape, TopAbs_SOLID)
    while it.More():
        yield it.Current()
        it.Next()


def labels(sequence):
    for i in range(1, sequence.Length() + 1):
        yield sequence.Value(i)


def configure(reader):
    reader.SetNameMode(True)
    reader.SetMatMode(True)
    reader.SetProductMetaMode(True)


def inventory(doc, shape):
    # One-based solid positions are the Body N node names in the model GLB.
    # Verify placement AND shape identity, consuming coincident copies once.
    remaining = defaultdict(list)
    count = 0
    for count, solid in enumerate(solids(shape), 1):
        if count > MAX_SOLIDS:
            raise OverflowError()
        remaining[hash(solid)].append((count, solid))
    if count == 0:
        raise ValueError("no solids")
    tool = XCAFDoc_DocumentTool.ShapeTool_s(doc.Main())
    roots = Sequence_TDF_Label()
    tool.GetFreeShapes(roots)
    nodes, rows = [], []
    groups = {}
    measured = {}
    visited = 0

    def visit(label, parent, placement, path):
        nonlocal visited
        visited += 1
        if visited > MAX_OCCURRENCES or len(path) >= MAX_DEPTH:
            raise OverflowError()
        definition = TDF_Label()
        ref = tool.GetReferredShape_s(label, definition)
        if not ref:
            definition = label
        key = entry(definition)
        if key in path:
            raise ValueError("cyclic STEP assembly")
        placed = tool.GetShape_s(label).Moved(placement)
        number, title = named_product(tool, definition)
        node = {"parent": parent, "name": name(label) if ref else None}
        if tool.IsAssembly_s(definition):
            children = Sequence_TDF_Label()
            if not tool.GetComponents_s(definition, children):
                raise ValueError("missing assembly references")
            i = len(nodes)
            nodes.append(dict(node, assembly=title, number=number))
            for child in labels(children):
                visit(child, i, placed.Location(), path | {key})
            if len(nodes) == i + 1:
                nodes.pop()
            return

        ids = []
        for solid in solids(placed):
            bucket = remaining.get(hash(solid), [])
            for n, (idx, target) in enumerate(bucket):
                if solid.IsSame(target):
                    ids.append(idx)
                    bucket.pop(n)
                    break
            else:
                raise ValueError("unmatched solid placement")
        if not ids:  # Auxiliary points, wires and drawing labels are not parts.
            return
        mat, density = material(label) or material(definition) or (None, None)
        anonymous = not (number or title)
        volume = signature = None
        if len(ids) == 1 and (density or anonymous):
            if key not in measured:
                measured[key] = measurements(next(solids(placed)), anonymous)
            volume, signature = measured[key]
        identity = (signature or key, mat, density)
        if identity not in groups:
            mass = volume * density / 1e9 if volume and density else None
            groups[identity] = len(rows)
            rows.append(
                {
                    "number": number,
                    "name": title,
                    "quantity": 0,
                    "material": mat,
                    "geometry_key": signature,
                    "density_kg_m3": density,
                    "mass_kg": mass,
                }
            )
        index = groups[identity]
        rows[index]["quantity"] += 1
        nodes.append(dict(node, part=index, bodies=ids))

    for root in labels(roots):
        visit(root, None, TopLoc_Location(), set())
    if not rows or any(remaining.values()):
        raise ValueError("incomplete mapping")
    total = None
    if all(row["mass_kg"] is not None for row in rows):
        total = math.fsum(row["quantity"] * row["mass_kg"] for row in rows)
    return {"nodes": nodes, "parts": rows, "total_mass_kg": total}


def extract(doc, shape):
    try:
        return {"version": 1, "status": "ok", "current": inventory(doc, shape)}
    except OverflowError:
        return {"version": 1, "status": "limit"}
    except Exception:
        return {"version": 1, "status": "unavailable"}


def from_session(session, count):
    # Transfer the existing in-memory STEP model to XDE only in the optional
    # reader. CAD Diff retains its original geometry and boolean workflow.
    reader = STEPCAFControl_Reader(session, False)
    configure(reader)
    reader.SetColorMode(False)
    reader.SetLayerMode(False)
    reader.SetPropsMode(False)
    doc = TDocStd_Document(TCollection_ExtendedString("MDTV-XCAF"))
    if not reader.Transfer(doc):
        return {"version": 1, "status": "unavailable"}
    shape = reader.Reader().OneShape()
    if sum(1 for _ in solids(shape)) != count:
        return {"version": 1, "status": "unavailable"}
    return extract(doc, shape)


def changed_fields(a, b):
    fields = [k for k in ("quantity", "name", "material") if a[k] != b[k]]
    for k in ("density_kg_m3", "mass_kg"):
        if a[k] != b[k] and (
            a[k] is None or b[k] is None or not math.isclose(a[k], b[k], rel_tol=1e-6, abs_tol=1e-10)
        ):
            fields.append(k)
    return fields


def compare(before, after):
    for side in (before, after):
        if side.get("status") != "ok":
            return {"version": 1, "status": side.get("status", "unavailable")}
    old = before["current"]
    new = after["current"]

    def keys(items):
        result = defaultdict(list)
        for i, row in enumerate(items):
            # Prefer product numbers, then names, then qualified geometric estimates.
            key = ("number", row["number"]) if row["number"] else ("name", row["name"])
            if not key[1]:
                key = ("geometry", row["geometry_key"])
            # Equal quantities alone do not identify an unnamed multi-solid part.
            if key[1]:
                result[key].append(i)
        return result

    left, right = keys(old["parts"]), keys(new["parts"])
    pairs = {}
    for key, indexes in left.items():
        candidates = set(right.get(key, ()))
        # Distinct definitions can share a designation. First cancel equal
        # rows as a multiset, independent of traversal order.
        for exact in (True, False):
            for i in indexes:
                if i in pairs:
                    continue
                a = old["parts"][i]
                for j in sorted(candidates):
                    b = new["parts"][j]
                    equal = (a == b) if exact else not changed_fields(a, b)
                    if equal:
                        pairs[i] = j
                        candidates.remove(j)
                        break
        missing = [i for i in indexes if i not in pairs]
        if key[1] and len(missing) == len(candidates) == 1:
            pairs[missing[0]] = candidates.pop()
    edits = []
    for i, a in enumerate(old["parts"]):
        if i not in pairs:
            edits.append({"before": i, "after": None, "fields": ["removed"]})
            continue
        j = pairs[i]
        b = new["parts"][j]
        fields = changed_fields(a, b)
        if fields:
            edits.append({"before": i, "after": j, "fields": fields})
    matched = set(pairs.values())
    for j in range(len(new["parts"])):
        if j not in matched:
            edits.append({"before": None, "after": j, "fields": ["added"]})
    return {"version": 1, "status": "ok", "before": old, "current": new, "changes": edits}
