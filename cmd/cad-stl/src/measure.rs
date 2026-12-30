use crate::{Point, Triangle};
use serde_json::{json, Value};

pub(super) fn vertex_ids(points: &[Point]) -> Vec<u32> {
    // All coordinates are finite. Exact equality also merges +0 and -0.
    // Two compact index arrays bound memory even for entirely unique points.
    let mut order: Vec<_> = (0..points.len() as u32).collect();
    order.sort_unstable_by(|&a, &b| points[a as usize].partial_cmp(&points[b as usize]).unwrap());
    let mut ids = vec![0; points.len()];
    let mut last = points[order[0] as usize];
    let mut id = 0;
    for i in order {
        let p = points[i as usize];
        if p != last {
            last = p;
            id += 1;
        }
        ids[i as usize] = id;
    }
    ids
}

fn root(parent: &mut [u32], face: u32) -> usize {
    let mut i = face as usize;
    while parent[i] as usize != i {
        parent[i] = parent[parent[i] as usize];
        i = parent[i] as usize;
    }
    i
}

struct Edge {
    pair: [u32; 2],
    // The low bit records the orientation relative to the sorted pair.
    oriented_face: u32,
}

fn shells(triangles: &[Triangle], findings: &mut Vec<&'static str>) -> Option<Vec<u32>> {
    let ids = vertex_ids(triangles.as_flattened());
    let mut edges = Vec::with_capacity(ids.len());
    let mut degenerate = false;
    for (i, &[a, b, c]) in ids.as_chunks::<3>().0.iter().enumerate() {
        if a == b || b == c || a == c {
            degenerate = true;
            continue;
        }
        for (u, v) in [(a, b), (b, c), (c, a)] {
            edges.push(Edge {
                pair: [u.min(v), u.max(v)],
                oriented_face: 2 * i as u32 + u32::from(u < v),
            });
        }
    }
    drop(ids);
    edges.sort_unstable_by_key(|e| e.pair);
    let mut parent: Vec<_> = (0..triangles.len() as u32).collect();
    let (mut open, mut multiple, mut flipped) = (false, false, false);
    for group in edges.chunk_by(|x, y| x.pair == y.pair) {
        match group {
            [_] => open = true,
            [x, y] if x.oriented_face % 2 == y.oriented_face % 2 => flipped = true,
            [x, y] => {
                let a = root(&mut parent, x.oriented_face / 2);
                let b = root(&mut parent, y.oriented_face / 2);
                parent[a] = b as u32;
            }
            _ => multiple = true,
        }
    }
    if open {
        findings.push("stl_open");
    }
    if multiple {
        findings.push("stl_non_manifold");
    }
    if flipped {
        findings.push("stl_unoriented");
    }
    (!degenerate && findings.is_empty()).then_some(parent)
}

pub(super) fn sub(a: Point, b: Point) -> Point {
    std::array::from_fn(|i| a[i] - b[i])
}

pub(super) fn dot(a: Point, b: Point) -> f64 {
    a[0] * b[0] + a[1] * b[1] + a[2] * b[2]
}

pub(super) fn cross(a: Point, b: Point) -> Point {
    [
        a[1] * b[2] - a[2] * b[1],
        a[2] * b[0] - a[0] * b[2],
        a[0] * b[1] - a[1] * b[0],
    ]
}

fn mass(
    triangles: &[Triangle],
    findings: &mut Vec<&'static str>,
) -> Result<(f64, f64), &'static str> {
    let mut parent = shells(triangles, findings).ok_or("stl_not_watertight")?;
    let mut sums = vec![0.; triangles.len()];
    let mut area = 0.;
    for (i, &[a, b, c]) in triangles.iter().enumerate() {
        let shell = root(&mut parent, i as u32);
        // Use a point on this shell as the origin to avoid catastrophic
        // cancellation when the part is far from the world origin.
        let origin = triangles[shell][0];
        let normal = cross(sub(b, a), sub(c, a));
        sums[shell] += dot(sub(a, origin), normal);
        area += dot(normal, normal).sqrt() * 0.5;
    }
    let mut total = 0.;
    let (mut positive, mut negative) = (false, false);
    for (i, sum) in sums.into_iter().enumerate() {
        if parent[i] as usize != i {
            continue;
        }
        if sum == 0. || !sum.is_finite() {
            return Err("invalid_solid");
        }
        positive |= sum > 0.;
        negative |= sum < 0.;
        total += sum / 6.;
    }
    if total == 0. || !total.is_finite() || !area.is_finite() || area <= 0. {
        Err("invalid_solid")
    } else if positive && negative {
        Err("stl_ambiguous_shells")
    } else if negative {
        Err("negative_volume")
    } else {
        Ok((total, area))
    }
}

pub fn draft(triangles: &[Triangle]) -> Value {
    let mut lo = triangles[0][0];
    let mut hi = lo;
    for p in triangles.as_flattened() {
        for i in 0..3 {
            lo[i] = lo[i].min(p[i]);
            hi[i] = hi[i].max(p[i]);
        }
    }
    let mut findings = Vec::new();
    let (volume, area, reason) = match mass(triangles, &mut findings) {
        Ok((v, a)) => (Some(v), Some(a), ""),
        Err(reason) => (None, None, reason),
    };
    json!({
        "format":"stl", "declared_unit":"", "declared_unit_raw":"", "applied_factor":null,
        "bbox":{"min":lo,"max":hi}, "solids":null, "closed_solids":null,
        "volume":volume, "area":area, "null_reason":reason,
        "triangles":triangles.len(), "mesh_findings":findings,
    })
}
