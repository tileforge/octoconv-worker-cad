//! Fallback geometry only. Go verifies the per-body results against Open CASCADE.
use brep_kernel as kernel;
use rayon::prelude::*;
use serde_json::{json, Value};
use std::fs::File;
use std::io::{BufWriter, Read, Write};
use std::os::fd::FromRawFd;
use std::path::Path;
use std::process::ExitCode;

type Point = [f64; 3];
type Result<T> = std::result::Result<T, &'static str>;

fn sub(a: Point, b: Point) -> Point {
    std::array::from_fn(|i| a[i] - b[i])
}

fn norm(p: Point) -> f64 {
    p.iter().map(|x| x * x).sum::<f64>().sqrt()
}

// Validate the f32 coordinates VTK will actually see. Precision loss can
// merge distinct vertices even when the original f64 mesh was watertight.
type Vertex = [u32; 3];

fn closed(edges: &mut [(Vertex, Vertex)]) -> bool {
    edges.sort_unstable_by_key(|&(a, b)| (a.min(b), a.max(b)));
    edges
        .chunk_by(|&(a, b), &(c, d)| (a.min(b), a.max(b)) == (c.min(d), c.max(d)))
        .all(|group| matches!(group, [(a,b),(c,d)] if a != b && a == d && b == c))
}

fn measure_bodies(solids: &mut [kernel::BrepSolid]) -> Result<Vec<kernel::MassProperties>> {
    solids
        .par_iter_mut()
        .with_max_len(1)
        .map(|solid| {
            let props = kernel::solid_mass_properties(solid).map_err(|_| "mass_properties")?;
            if !props.volume.is_finite()
                || props.volume <= 0.
                || !props.surface_area.is_finite()
                || props.surface_area <= 0.
            {
                return Err("invalid_solid");
            }
            Ok(props)
        })
        .collect()
}

fn triangulate(text: &str, limit: usize, count: usize, mut out: impl Write) -> Result<Value> {
    let mut report = kernel::import_step_report(text).map_err(|_| "step_import")?;
    if report.failed != 0
        || report.sheets_skipped != 0
        || report.solids.is_empty()
        || report.solids.len() != count
        || report.solids.iter().any(|s| !s.kind.is_solid())
    {
        return Err("incomplete_assembly");
    }
    // The kernel memoizes mass on each solid. Give each task exclusive
    // access to one solid, then zip the indexed results in occurrence order.
    // Keep one live tessellation and one triangle budget for the whole job.
    let masses = measure_bodies(&mut report.solids)?;
    let mut bodies = Vec::with_capacity(count);
    let mut total = 0;
    for (solid, props) in report.solids.iter().zip(masses) {
        // Small parts in a large assembly need their own deflection.
        let mut lo = [f64::INFINITY; 3];
        let mut hi = [f64::NEG_INFINITY; 3];
        for v in &solid.vertices {
            for (i, x) in [v.point.x, v.point.y, v.point.z].into_iter().enumerate() {
                lo[i] = lo[i].min(x);
                hi[i] = hi[i].max(x);
            }
        }
        let span = norm(sub(hi, lo));
        let deflection = if span.is_finite() && span > 0. {
            (span * 0.0005).min(0.05)
        } else {
            0.01
        };
        let mesh =
            kernel::tessellate_brep_watertight(solid, deflection).map_err(|_| "tessellation")?;
        let (faces, tail) = mesh.indices.as_chunks::<3>();
        if faces.is_empty() || !tail.is_empty() {
            return Err("empty_body");
        }
        if faces.len() > limit - total {
            return Err("triangle_limit");
        }
        let mut edges = Vec::with_capacity(mesh.indices.len());
        for indices in faces {
            let mut vertices = [[0; 3]; 3];
            for (&index, vertex) in indices.iter().zip(&mut vertices) {
                let offset = index as usize * 3;
                let p = mesh.positions.get(offset..offset + 3).ok_or("bad_index")?;
                for (key, &x) in vertex.iter_mut().zip(p) {
                    let coord = x as f32;
                    if !coord.is_finite() || x.abs() > 1e12 {
                        return Err("invalid_vertex");
                    }
                    *key = if coord == 0. { 0 } else { coord.to_bits() };
                    out.write_all(&coord.to_le_bytes())
                        .map_err(|_| "mesh_write")?;
                }
            }
            let [a, b, c] = vertices;
            edges.extend([(a, b), (b, c), (c, a)]);
        }
        if !closed(&mut edges) {
            return Err("mesh_not_closed");
        }
        total += faces.len();
        bodies.push(
            json!({"triangles":faces.len(), "volume":props.volume, "area":props.surface_area}),
        );
    }
    out.flush().map_err(|_| "mesh_write")?;
    Ok(json!({"stage":"mesh", "verdict":"ok", "triangles":total, "step_bodies":bodies}))
}

fn run(path: &Path, max_bytes: u64, triangles: usize, count: usize) -> Result<Value> {
    // SAFETY: dup returns a new owned descriptor or -1 if the worker did
    // not pass a mesh buffer. No input or output files have been opened yet.
    let fd = unsafe { libc::dup(3) };
    if fd < 0 {
        return Err("missing_mesh_fd");
    }
    // SAFETY: fd is an exclusively owned duplicate.
    let file = unsafe { File::from_raw_fd(fd) };
    let mut bytes = Vec::new();
    File::open(path)
        .and_then(|f| f.take(max_bytes + 1).read_to_end(&mut bytes))
        .map_err(|_| "read_failed")?;
    if bytes.len() as u64 > max_bytes {
        return Err("input_limit");
    }
    let text = std::str::from_utf8(&bytes).map_err(|_| "encoding")?;
    triangulate(text, triangles, count, BufWriter::new(file))
}

fn main() -> ExitCode {
    let args: Vec<_> = std::env::args_os().skip(1).collect();
    let [bytes, triangles, count, path] = args.as_slice() else {
        return ExitCode::from(64);
    };
    let (Some(bytes), Some(triangles), Some(count)) = (
        bytes.to_str().and_then(|s| s.parse::<u32>().ok()),
        triangles.to_str().and_then(|s| s.parse::<usize>().ok()),
        count.to_str().and_then(|s| s.parse::<usize>().ok()),
    ) else {
        return ExitCode::from(64);
    };
    let (result, code) = match run(path.as_ref(), bytes.into(), triangles, count) {
        Ok(v) => (v, ExitCode::SUCCESS),
        Err("triangle_limit") => (
            json!({"stage":"mesh","verdict":"too_complex","reason":"triangle_limit"}),
            ExitCode::from(4),
        ),
        Err(reason) => (
            json!({"stage":"mesh","verdict":"incomplete","reason":reason}),
            ExitCode::from(2),
        ),
    };
    println!("CADVERDICT {result}");
    code
}

#[cfg(test)]
mod tests {
    use super::*;
    const STEP: &str =
        include_str!("../../../internal/convert/testdata/cad/synthetic/units_inch.step");

    #[test]
    fn mass_results_stay_with_their_occurrences() {
        let mut solids: Vec<_> = [3., 1., 9., 2., 6., 5.]
            .into_iter()
            .map(|width| {
                kernel::make_box_brep(kernel::Vec3::new(0., 0., 0.), width, 2., 4.).unwrap()
            })
            .collect();
        let mut serial = solids.clone();
        let pool = rayon::ThreadPoolBuilder::new()
            .num_threads(3)
            .build()
            .unwrap();
        let measured = pool.install(|| measure_bodies(&mut solids)).unwrap();
        assert_eq!(measured.len(), serial.len());
        for (solid, actual) in serial.iter_mut().zip(measured) {
            let expected = kernel::solid_mass_properties(solid).unwrap();
            assert_eq!(actual.volume.to_bits(), expected.volume.to_bits());
            assert_eq!(
                actual.surface_area.to_bits(),
                expected.surface_area.to_bits()
            );
        }
    }

    #[test]
    fn a_single_invalid_solid_rejects_the_batch() {
        let solid = kernel::make_box_brep(kernel::Vec3::new(0., 0., 0.), 1., 2., 4.).unwrap();
        let mut broken = solid.clone();
        broken.shells.clear();
        assert!(measure_bodies(&mut [solid, broken]).is_err());
    }

    #[test]
    fn requires_exactly_two_opposite_edges_after_rounding() {
        let (a, b) = ([1; 3], [2; 3]);
        assert!(closed(&mut [(a, b), (b, a)]));
        assert!(!closed(&mut [(a, b)]));
        assert!(!closed(&mut [(a, b), (a, b)]));
        assert!(!closed(&mut [(a, a), (a, a)]));
        assert!(!closed(&mut [(a, b), (b, a), (a, b), (b, a)]));
    }

    #[test]
    fn box_is_tessellated_in_millimetres() {
        let mut buf = Vec::new();
        let v = triangulate(STEP, 12, 1, &mut buf).unwrap();
        assert_eq!(v["triangles"], 12);
        assert_eq!(buf.len(), 12 * 36);
        let body = &v["step_bodies"][0];
        assert!((body["volume"].as_f64().unwrap() - 6.0 * 25.4f64.powi(3)).abs() < 1e-4);
        assert!((body["area"].as_f64().unwrap() - 22.0 * 25.4f64.powi(2)).abs() < 1e-4);
    }

    #[test]
    fn refuses_missing_bodies_and_over_budget_meshes() {
        assert_eq!(
            triangulate(STEP, 12, 2, std::io::sink()),
            Err("incomplete_assembly")
        );
        assert_eq!(
            triangulate(STEP, 11, 1, std::io::sink()),
            Err("triangle_limit")
        );
        assert!(triangulate("bad STEP", 12, 1, std::io::sink()).is_err());
    }
}
