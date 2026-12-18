//! Experimental Linux cad-mesh adapter for the pinned preview corpus only.
mod stl;
mod units;

use brep_kernel as kernel;
use serde_json::{json, Value};
use std::fs::{self, File};
use std::io::{BufWriter, Write};
use std::os::fd::FromRawFd;
use std::path::PathBuf;

type Point = [f64; 3];
type Triangle = [Point; 3];
type Result<T> = std::result::Result<T, String>;
const MAX_TRIANGLES: usize = 3_835_382;

struct Request {
    format: String,
    input: PathBuf,
    measure: Option<PathBuf>,
    export: Option<PathBuf>,
    limit: usize,
}

fn request() -> Result<Request> {
    let mut args = std::env::args().skip(1);
    let mut format = String::new();
    let mut paths = Vec::new();
    let mut measure = None;
    let mut shared = false;
    let mut limit = MAX_TRIANGLES;
    while let Some(arg) = args.next() {
        let mut next = || args.next().ok_or_else(|| "missing_argument".to_string());
        match arg.as_str() {
            "stats" if format.is_empty() => format = "stl".into(),
            "--format" => format = next()?,
            "--measure" => measure = Some(PathBuf::from(next()?)),
            "--quality" if next()? == "standard" => {}
            "--mesh-fd" if next()? == "3" => shared = true,
            "--max-triangles" => limit = next()?.parse().map_err(|_| "invalid_limit")?,
            _ if arg.starts_with('-') => return Err("unsupported_option".into()),
            _ => paths.push(PathBuf::from(arg)),
        }
    }
    if !matches!(format.as_str(), "step" | "iges" | "stl")
        || paths.len() != if shared { 1 } else { 2 }
        || !(1..=MAX_TRIANGLES).contains(&limit)
    {
        return Err("unsupported_request".into());
    }
    Ok(Request {
        format,
        input: paths.remove(0),
        measure,
        export: paths.pop(),
        limit,
    })
}

#[derive(Clone, Copy)]
struct Bounds {
    lo: Point,
    hi: Point,
}
impl Bounds {
    fn new() -> Self {
        Self {
            lo: [f64::INFINITY; 3],
            hi: [f64::NEG_INFINITY; 3],
        }
    }
    fn add(&mut self, p: Point) -> Result<()> {
        for (i, x) in p.into_iter().enumerate() {
            if !x.is_finite() || x.abs() > 1e12 {
                return Err("invalid_vertex".into());
            }
            self.lo[i] = self.lo[i].min(x);
            self.hi[i] = self.hi[i].max(x);
        }
        Ok(())
    }
    fn diagonal(&self) -> f64 {
        (0..3)
            .map(|i| (self.hi[i] - self.lo[i]).powi(2))
            .sum::<f64>()
            .sqrt()
    }
    fn json(&self) -> Value {
        json!({"min":self.lo,"max":self.hi})
    }
}

struct Model {
    triangles: Vec<Triangle>,
    bodies: Vec<Value>,
    mass: std::result::Result<(f64, f64), &'static str>,
    findings: Vec<&'static str>,
}

fn import(format: &str, text: &str) -> Result<Vec<kernel::BrepSolid>> {
    if format == "iges" {
        return kernel::import_iges(text).map_err(|_| "iges_import".into());
    }
    // A report may contain usable bodies next to failed ones. Refuse a
    // partial assembly instead of timing a preview of the surviving fragment.
    let report = kernel::import_step_report(text).map_err(|_| "step_import")?;
    if report.failed > 0 {
        return Err("step_failed_bodies".into());
    }
    if report.solids.is_empty() {
        // The regular entry point also handles sheet-only and tessellated STEP.
        return kernel::import_step(text).map_err(|_| "step_no_bodies".into());
    }
    if report.sheets_skipped > 0 {
        return Err("step_skipped_sheets".into());
    }
    Ok(report.solids)
}

fn brep(format: &str, text: &str, limit: usize) -> Result<Model> {
    let shapes = import(format, text)?;
    if shapes.is_empty() {
        return Err("empty_import".into());
    }
    let mut extent = Bounds::new();
    for body in &shapes {
        for v in &body.vertices {
            extent.add([v.point.x, v.point.y, v.point.z])?;
        }
    }
    let diag = extent.diagonal();
    // Display deflection relative to the imported vertex span, in mm.
    let tol = if diag.is_finite() && diag > 0.0 {
        0.001 * diag
    } else {
        0.01
    };
    let mut triangles = Vec::new();
    let mut bodies = Vec::new();
    let (mut volume, mut area) = (0.0, 0.0);
    for shape in &shapes {
        let solid = shape.kind.is_solid();
        let mesh = if solid {
            kernel::tessellate_brep_watertight(shape, tol)
        } else {
            kernel::tessellate_brep_watertight_face_stride(shape, tol, 1, 0)
        }
        .map_err(|_| "tessellation")?;
        let (faces, trailing) = mesh.indices.as_chunks::<3>();
        if faces.is_empty() || !trailing.is_empty() {
            return Err("empty_body".into());
        }
        if faces.len() > limit - triangles.len() {
            return Err("triangle_limit".into());
        }
        let mut bounds = Bounds::new();
        for ids in faces {
            let mut tri = [[0.0; 3]; 3];
            for (p, &id) in tri.iter_mut().zip(ids) {
                let j = 3 * id as usize;
                p.copy_from_slice(mesh.positions.get(j..j + 3).ok_or("bad_index")?);
                bounds.add(*p)?;
            }
            triangles.push(tri);
        }
        if solid {
            let props = kernel::solid_mass_properties(shape).map_err(|_| "mass_properties")?;
            if !props.volume.is_finite()
                || !props.surface_area.is_finite()
                || props.volume <= 0.0
                || props.surface_area <= 0.0
            {
                return Err("invalid_mass".into());
            }
            volume += props.volume;
            area += props.surface_area;
            bodies.push(json!({"bbox":bounds.json()}));
        }
    }
    let mass = if bodies.is_empty() {
        Err("no_solids")
    } else {
        Ok((volume, area))
    };
    Ok(Model {
        triangles,
        bodies,
        mass,
        findings: Vec::new(),
    })
}

fn write_mesh(tris: &[Triangle], export: Option<PathBuf>) -> std::io::Result<()> {
    let binary = export.is_some();
    let file = match export {
        Some(path) => File::create(path)?,
        None => {
            // SAFETY: dup returns an independent handle or an error if fd 3
            // was not provided by the benchmark runner.
            let fd = unsafe { libc::dup(3) };
            if fd < 0 {
                return Err(std::io::Error::last_os_error());
            }
            // SAFETY: dup returned a valid, exclusively owned descriptor.
            unsafe { File::from_raw_fd(fd) }
        }
    };
    let mut writer = BufWriter::with_capacity(256 * 1024, file);
    if binary {
        writer.write_all(&[0; 80])?;
        writer.write_all(&(tris.len() as u32).to_le_bytes())?;
    }
    for tri in tris {
        if binary {
            writer.write_all(&[0; 12])?
        }
        for &x in tri.iter().flatten() {
            writer.write_all(&(x as f32).to_le_bytes())?
        }
        if binary {
            writer.write_all(&[0; 2])?
        }
    }
    writer.flush()
}

fn run() -> Result<usize> {
    let req = request()?;
    let data = fs::read(&req.input).map_err(|_| "read_failed")?;
    let (model, unit) = if req.format == "stl" {
        (stl::parse(&data, req.limit)?, None)
    } else {
        let text = String::from_utf8_lossy(&data);
        (
            brep(&req.format, &text, req.limit)?,
            units::declared(&req.format, &text),
        )
    };
    let count = model.triangles.len();
    if count == 0 {
        return Err("empty_mesh".into());
    }
    let mut bounds = Bounds::new();
    for p in model.triangles.iter().flatten() {
        bounds.add(*p)?
    }
    if let Some(path) = req.measure {
        let cad = req.format != "stl";
        let mut doc = json!({
            "format":req.format, "declared_unit":unit.map(|u|u.0).unwrap_or(""),
            "declared_unit_raw":"", "applied_factor":unit.map(|u|u.1),
            "bbox":bounds.json(),"solids":cad.then_some(model.bodies.len()),
            "closed_solids":cad.then_some(model.bodies.len()),
            "volume":model.mass.ok().map(|m|m.0),"area":model.mass.ok().map(|m|m.1),
            "null_reason":model.mass.err().unwrap_or(""),"triangles":count,
        });
        if !model.bodies.is_empty() {
            doc["bodies"] = Value::Array(model.bodies)
        }
        if !model.findings.is_empty() {
            doc["mesh_findings"] = json!(model.findings)
        }
        fs::write(path, doc.to_string()).map_err(|_| "measure_write")?;
    }
    write_mesh(&model.triangles, req.export).map_err(|_| "mesh_write")?;
    Ok(count)
}

fn main() {
    let (count, status, reason) = match run() {
        Ok(n) => (n, "ok", String::new()),
        Err(e) if e == "triangle_limit" => (0, "too_complex", e),
        Err(e) => (0, "unreadable", e),
    };
    println!(
        "CADVERDICT {}",
        json!({"stage":"mesh","verdict":status,"triangles":count,"reason":reason})
    );
    if count == 0 {
        std::process::exit(2)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn preflight_box_is_converted_to_mm_once() {
        let step =
            include_str!("../../../../internal/convert/testdata/cad/synthetic/units_inch.step");
        assert_eq!(units::declared("step", step), Some(("inch", 25.4)));
        let model = brep("step", step, 12).unwrap();
        assert_eq!(model.triangles.len(), 12);
        assert_eq!(model.bodies.len(), 1);
        let (v, a) = model.mass.unwrap();
        assert!((v / 25.4f64.powi(3) - 6.).abs() < 1e-6);
        assert!((a / 25.4f64.powi(2) - 22.).abs() < 1e-6);
        assert!(brep("step", step, 11).is_err());
    }

    #[test]
    fn iges_unit_field_skips_embedded_delimiters() {
        let row = format!("{:<72}G      1", ",,5Ha,b,c,,,,,32,38,6,99,15,1,1,2HIN,");
        assert_eq!(units::declared("iges", &row), Some(("inch", 25.4)));
    }
}
