//! Conservative STL repair. Work on exact vertex identities, never weld by distance.
use crate::measure::{cross, dot, draft, sub, vertex_ids};
use crate::{read, Error, Point, Triangle};
use serde_json::{json, Value};
use std::fs::File;
use std::io::{self, BufWriter, Write};
use std::path::Path;

fn normal([a, b, c]: Triangle) -> Point {
    cross(sub(b, a), sub(c, a))
}

struct Edge {
    ends: [u32; 2],
    face: usize,
    forward: bool,
}

fn edges(ids: &[u32], skip: &[bool]) -> Vec<Edge> {
    let mut edges = Vec::with_capacity(ids.len());
    for (face, &[a, b, c]) in ids.as_chunks::<3>().0.iter().enumerate() {
        if skip[face] {
            continue;
        }
        for (u, v) in [(a, b), (b, c), (c, a)] {
            edges.push(Edge {
                ends: [u.min(v), u.max(v)],
                face,
                forward: u < v,
            });
        }
    }
    edges.sort_unstable_by_key(|e| e.ends);
    edges
}

// Edge counts include repeated faces before cleanup, but never zero-area faces.
fn inspect(faces: &[Triangle]) -> (Value, Vec<bool>) {
    let ids = vertex_ids(faces.as_flattened());
    let mut skip: Vec<_> = faces.iter().map(|&f| normal(f) == [0.; 3]).collect();
    let degenerate = skip.iter().filter(|&&v| v).count();
    let (mut open, mut multiple, mut inconsistent) = (0, 0, 0);
    let all = edges(&ids, &skip);
    for group in all.chunk_by(|a, b| a.ends == b.ends) {
        match group {
            [_] => open += 1,
            [a, b] if a.forward == b.forward => inconsistent += 1,
            [_, _] => {}
            _ => multiple += 1,
        }
    }
    drop(all);
    let mut keys = Vec::with_capacity(faces.len());
    for (i, &tri) in ids.as_chunks::<3>().0.iter().enumerate() {
        if !skip[i] {
            let mut key = tri;
            key.sort_unstable();
            keys.push((key, i));
        }
    }
    keys.sort_unstable();
    let mut duplicates = 0;
    for pair in keys.windows(2) {
        if pair[0].0 == pair[1].0 {
            skip[pair[1].1] = true;
            duplicates += 1;
        }
    }
    drop(keys);
    let mut stats = draft(faces);
    stats["degenerate_faces"] = json!(degenerate);
    stats["duplicate_faces"] = json!(duplicates);
    stats["open_edges"] = json!(open);
    stats["non_manifold_edges"] = json!(multiple);
    stats["inconsistent_edges"] = json!(inconsistent);
    if degenerate + duplicates > 0 {
        stats["volume"] = Value::Null;
        stats["area"] = Value::Null;
        stats["null_reason"] = json!("invalid_faces");
    }
    (stats, skip)
}

// Propagate winding parity across paired edges. A component with a
// contradictory cycle or a shared edge of degree >2 is left for review.
fn orient(faces: &mut [Triangle], original_count: usize) -> usize {
    let ids = vertex_ids(faces.as_flattened());
    let edges = edges(&ids, &vec![false; faces.len()]);
    let mut adj = vec![[u32::MAX; 3]; faces.len()];
    let mut blocked = vec![false; faces.len()];
    let mut open = vec![false; faces.len()];
    for group in edges.chunk_by(|a, b| a.ends == b.ends) {
        match group {
            [a] => open[a.face] = true,
            [a, b] => {
                let parity = u32::from(a.forward == b.forward);
                for (p, q) in [(a, b), (b, a)] {
                    // Each triangle contributes exactly three edges.
                    let slot = adj[p.face].iter_mut().find(|n| **n == u32::MAX).unwrap();
                    *slot = (q.face as u32) * 2 + parity;
                }
            }
            _ => {
                for e in group {
                    blocked[e.face] = true
                }
            }
        }
    }
    drop(edges);
    let mut state = vec![None; faces.len()];
    let mut flipped = 0;
    let mut component = Vec::new();
    for start in 0..faces.len() {
        if state[start].is_some() {
            continue;
        }
        component.clear();
        component.push(start);
        state[start] = Some(false);
        let (mut conflict, mut closed) = (false, true);
        let mut pos = 0;
        while pos < component.len() {
            let i = component[pos];
            pos += 1;
            conflict |= blocked[i];
            closed &= !open[i];
            for n in adj[i].into_iter().filter(|&n| n != u32::MAX) {
                let j = (n / 2) as usize;
                let reverse = state[i].unwrap() ^ (n % 2 == 1);
                if let Some(other) = state[j] {
                    conflict |= other != reverse
                } else {
                    state[j] = Some(reverse);
                    component.push(j);
                }
            }
        }
        if conflict {
            continue;
        }
        // Only a lone closed shell has unambiguous outward orientation.
        // A nested shell may be an intentional void. Minimize edits there.
        let mut invert = component
            .iter()
            .filter(|&&i| state[i] == Some(true))
            .count()
            > component.len() / 2;
        if closed && component.len() == faces.len() {
            let origin = faces[start][0];
            let volume6: f64 = component
                .iter()
                .map(|&i| {
                    let v = dot(sub(faces[i][0], origin), normal(faces[i]));
                    if state[i].unwrap() {
                        -v
                    } else {
                        v
                    }
                })
                .sum();
            if volume6 != 0. {
                invert = volume6 < 0.;
            }
        }
        for &i in &component {
            if state[i].unwrap() ^ invert {
                faces[i].swap(1, 2);
                flipped += usize::from(i < original_count);
            }
        }
    }
    flipped
}

// Only isolated, degree-two triangular boundary cycles can be capped.
// Use original coordinates. Never bridge a branch or seal a lone triangle.
fn fill_triangles(faces: &mut Vec<Triangle>, limit: usize) -> Result<usize, Error> {
    let ids = vertex_ids(faces.as_flattened());
    let sorted = edges(&ids, &vec![false; faces.len()]);
    let mut boundary = Vec::new();
    for group in sorted.chunk_by(|a, b| a.ends == b.ends) {
        match group {
            [edge] => {
                let [a, b] = edge.ends;
                boundary.push((a, b, edge.face));
                boundary.push((b, a, edge.face));
            }
            [_, _] => {}
            // Avoid adding geometry to a mesh with ambiguous connectivity.
            _ => return Ok(0),
        }
    }
    drop(sorted);
    boundary.sort_unstable();
    let mut neighbors = vec![None; ids.len()];
    for edges in boundary.chunk_by(|a, b| a.0 == b.0) {
        if let [a, b] = edges {
            neighbors[a.0 as usize] = Some([(a.1, a.2), (b.1, b.2)]);
        }
    }
    drop(boundary);
    let len = faces.len();
    for (a, entry) in neighbors.iter().enumerate() {
        let Some([(b, ab), (c, ac)]) = *entry else {
            continue;
        };
        let a = a as u32;
        if a >= b || ab == ac {
            continue;
        }
        let Some([(u, _), (v, bc)]) = neighbors[b as usize] else {
            continue;
        };
        let Some([(x, _), (y, _)]) = neighbors[c as usize] else {
            continue;
        };
        if (u, v) != (a, c) || (x, y) != (a, b) || bc == ab || bc == ac {
            continue;
        }
        let point = |i: usize, id: u32| {
            faces[i][ids[i * 3..i * 3 + 3].iter().position(|&v| v == id).unwrap()]
        };
        let face = [point(ab, a), point(ab, b), point(ac, c)];
        if normal(face) != [0.; 3] {
            if faces.len() >= limit {
                return Err(Error::Limit(faces.len() + 1));
            }
            faces.push(face);
        }
    }
    Ok(faces.len() - len)
}

pub(super) fn write_stl(out: impl Write, faces: &[Triangle]) -> io::Result<()> {
    let mut w = BufWriter::new(out);
    w.write_all(&[0; 80])?;
    w.write_all(&(faces.len() as u32).to_le_bytes())?;
    for &face in faces {
        let n = normal(face);
        let length = dot(n, n).sqrt();
        for v in n
            .map(|x| x / length)
            .into_iter()
            .chain(face.into_iter().flatten())
        {
            w.write_all(&(v as f32).to_le_bytes())?;
        }
        w.write_all(&[0; 2])?;
    }
    w.flush()
}

pub(super) fn repair(faces: &mut Vec<Triangle>, fill: bool, limit: usize) -> Result<Value, Error> {
    // Binary STL stores float32. Reject precision collapse instead of silently
    // merging distinct ASCII vertices or deleting a face created by rounding.
    let original_count = vertex_ids(faces.as_flattened()).into_iter().max();
    let mut rounded = false;
    for face in faces.iter_mut() {
        let flat = normal(*face) == [0.; 3];
        for v in face.as_flattened_mut() {
            let result = *v as f32 as f64;
            rounded |= result != *v;
            *v = result;
        }
        if flat != (normal(*face) == [0.; 3]) {
            return Err(Error::Malformed);
        }
    }
    if rounded && original_count != vertex_ids(faces.as_flattened()).into_iter().max() {
        return Err(Error::Malformed);
    }
    let (before, skip) = inspect(faces);
    let mut keep = skip.into_iter();
    faces.retain(|_| !keep.next().unwrap());
    if faces.is_empty() {
        return Err(Error::Empty);
    }
    let original_faces = faces.len();
    let filled = if fill {
        fill_triangles(faces, limit)?
    } else {
        0
    };
    let flipped = orient(faces, original_faces);
    let (after, _) = inspect(faces);
    let review = after["null_reason"] != ""
        || after["open_edges"] != 0
        || after["non_manifold_edges"] != 0
        || after["inconsistent_edges"] != 0;
    Ok(
        json!({"schema_version":1,"format":"stl","review_required":review,
        "removed_degenerate":before["degenerate_faces"],"removed_duplicates":before["duplicate_faces"],
        "flipped_faces":flipped,"filled_holes":filled,"fill_holes":fill,"rounded_to_float32":rounded,"before":before,"after":after}),
    )
}

pub(super) fn run(
    src: &Path,
    report: &Path,
    dest: &Path,
    fill: bool,
    limit: usize,
    max_bytes: u64,
) -> Result<usize, Error> {
    let mut faces = read::read(File::open(src)?, max_bytes, limit)?;
    let summary = repair(&mut faces, fill, limit)?;
    write_stl(File::create_new(dest)?, &faces)?;
    File::create_new(report)?.write_all(summary.to_string().as_bytes())?;
    Ok(faces.len())
}
