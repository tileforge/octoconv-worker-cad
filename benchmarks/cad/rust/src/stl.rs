//! Measure oriented STL shells without reconstructing CAD faces.
use crate::{kernel, Model, Point, Result};
use kernel::Vec3;
use std::collections::{BTreeMap, HashMap};

fn root(parent: &mut [usize], mut i: usize) -> usize {
    while parent[i] != i {
        parent[i] = parent[parent[i]];
        i = parent[i];
    }
    i
}

fn point([x, y, z]: Point) -> Vec3 {
    Vec3::new(x, y, z)
}

pub fn parse(bytes: &[u8], limit: usize) -> Result<Model> {
    let mut triangles = kernel::parse_stl_triangles(bytes)
        .map_err(|_| "stl_parse")?
        .triangles;
    if triangles.len() > limit {
        return Err("triangle_limit".into());
    }
    let mut vertices = HashMap::<[u32; 3], u32>::new();
    let mut edges = Vec::with_capacity(triangles.len() * 3);
    let mut parent: Vec<usize> = (0..triangles.len()).collect();
    let mut volumes = Vec::with_capacity(triangles.len());
    let mut area = 0.;
    let mut degenerate = false;
    for (i, t) in triangles.iter_mut().enumerate() {
        // Match the precision actually sent to VTK, including ASCII STL.
        for x in t.iter_mut().flatten() {
            *x = (*x as f32) as f64;
            if !x.is_finite() || x.abs() > 1e12 {
                return Err("invalid_vertex".into());
            }
        }
        let [a, b, c] = t.map(point);
        area += b.sub(a).cross(c.sub(a)).length() * 0.5;
        volumes.push(a.dot(b.cross(c)) / 6.);
        let ids = t.map(|p| {
            let next = vertices.len() as u32;
            *vertices
                .entry(p.map(|x| if x == 0. { 0 } else { (x as f32).to_bits() }))
                .or_insert(next)
        });
        if ids[0] == ids[1] || ids[1] == ids[2] || ids[0] == ids[2] {
            degenerate = true;
            continue;
        }
        for j in 0..3 {
            let (a, b) = (ids[j], ids[(j + 1) % 3]);
            edges.push((
                (u64::from(a.min(b)) << 32) | u64::from(a.max(b)),
                i as u32,
                a < b,
            ));
        }
    }
    drop(vertices);
    edges.sort_unstable_by_key(|e| e.0);
    let mut open = false;
    let mut multiple = false;
    let mut flipped = false;
    for group in edges.chunk_by(|a, b| a.0 == b.0) {
        match group {
            [_] => open = true,
            [a, b] if a.2 == b.2 => flipped = true,
            [a, b] => {
                let x = root(&mut parent, a.1 as usize);
                let y = root(&mut parent, b.1 as usize);
                parent[x] = y;
            }
            _ => multiple = true,
        }
    }
    drop(edges);
    let mut findings = Vec::new();
    if open {
        findings.push("stl_open")
    }
    if multiple {
        findings.push("stl_non_manifold")
    }
    if flipped {
        findings.push("stl_unoriented")
    }
    let mass = if degenerate || !findings.is_empty() {
        Err("stl_not_watertight")
    } else {
        // Stable component order keeps floating point sums reproducible.
        let mut shells = BTreeMap::<usize, f64>::new();
        for (i, v) in volumes.into_iter().enumerate() {
            *shells.entry(root(&mut parent, i)).or_default() += v;
        }
        let sum: f64 = shells.values().sum();
        if sum == 0. || shells.values().any(|v| *v == 0.) || area <= 0. {
            Err("invalid_solid")
        } else if shells.values().all(|v| *v > 0.) {
            Ok((sum, area))
        } else if shells.values().all(|v| *v < 0.) {
            Err("negative_volume")
        } else {
            Err("stl_ambiguous_shells")
        }
    };
    Ok(Model {
        triangles,
        bodies: Vec::new(),
        mass,
        findings,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    fn tetra() -> Vec<[[f32; 3]; 3]> {
        let o = [0., 0., 0.];
        let x = [1., 0., 0.];
        let y = [0., 1., 0.];
        let z = [0., 0., 1.];
        vec![[o, y, x], [o, x, z], [o, z, y], [x, y, z]]
    }

    fn binary(triangles: &[[[f32; 3]; 3]]) -> Vec<u8> {
        let mut bytes = vec![0; 80];
        bytes.extend((triangles.len() as u32).to_le_bytes());
        for tri in triangles {
            bytes.extend([0; 12]);
            for v in tri.iter().flatten() {
                bytes.extend(v.to_le_bytes());
            }
            bytes.extend([0; 2]);
        }
        bytes
    }

    #[test]
    fn checks_volume_winding_and_budget() {
        let mut tris = tetra();
        let data = binary(&tris);
        let (volume, area) = parse(&data, 4).unwrap().mass.unwrap();
        assert!((volume - 1. / 6.).abs() < 1e-10);
        assert!((area - (1.5 + 3f64.sqrt() / 2.)).abs() < 1e-10);
        assert!(parse(&data, 3).is_err());
        assert!(parse(&data[..data.len() - 1], 4).is_err());
        tris[0].swap(1, 2);
        let flipped = parse(&binary(&tris), 4).unwrap();
        assert!(flipped.findings.contains(&"stl_unoriented"));
        assert_eq!(flipped.mass, Err("stl_not_watertight"));
        let open = parse(&binary(&tris[1..]), 4).unwrap();
        assert!(open.findings.contains(&"stl_open"));
        assert!(open.mass.is_err());
    }

    #[test]
    fn disconnected_components_with_opposite_winding_are_ambiguous() {
        let mut tris = tetra();
        for mut tri in tetra() {
            tri.swap(1, 2);
            for p in &mut tri {
                p[0] = p[0] * 2. + 10.;
            }
            tris.push(tri);
        }
        let m = parse(&binary(&tris), 8).unwrap();
        assert_eq!(m.mass, Err("stl_ambiguous_shells"));
    }

    #[test]
    fn invalid_vertices_are_rejected() {
        let mut tris = tetra();
        tris[0][0][2] = f32::NAN;
        assert!(parse(&binary(&tris), 4).is_err());
    }
}
