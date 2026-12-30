//! STL preview stage. Go owns the job directory, limits and mesh descriptor.
mod measure;
mod read;
mod repair;

use read::Error;
use serde_json::json;
use std::fs::File;
use std::io::{self, BufWriter, Write};
use std::os::fd::FromRawFd;
use std::path::Path;
use std::process::ExitCode;

type Point = [f64; 3];
type Triangle = [Point; 3];

fn write_mesh(file: File, triangles: &[Triangle]) -> io::Result<()> {
    let mut out = BufWriter::new(file);
    for &coord in triangles.as_flattened().as_flattened() {
        out.write_all(&(coord as f32).to_le_bytes())?;
    }
    out.flush()
}

fn run(src: &Path, measure: &Path, fd: i32, limit: usize, max_bytes: u64) -> Result<usize, Error> {
    // SAFETY: dup returns a new owned descriptor or -1. Check for failure
    // before transferring the duplicate to File. Go retains the original.
    let fd = unsafe { libc::dup(fd) };
    if fd < 0 {
        return Err(io::Error::last_os_error().into());
    }
    // SAFETY: fd was just duplicated and has no other owner.
    let mesh = unsafe { File::from_raw_fd(fd) };
    let triangles = read::read(File::open(src)?, max_bytes, limit)?;
    let draft = measure::draft(&triangles);
    write_mesh(mesh, &triangles)?;
    File::create_new(measure)?.write_all(draft.to_string().as_bytes())?;
    Ok(triangles.len())
}

fn main() -> ExitCode {
    let args: Vec<_> = std::env::args_os().skip(1).collect();
    let [m, measure, f, destination, t, limit, b, max_bytes, src] = args.as_slice() else {
        return ExitCode::from(64);
    };
    if t != "--max-triangles" || b != "--max-bytes" {
        return ExitCode::from(64);
    }
    // Topology indices are u32, with three vertices per face.
    let Some(limit) = limit
        .to_str()
        .and_then(|s| s.parse().ok())
        .filter(|&n| n > 0 && n <= u32::MAX as usize / 3)
    else {
        return ExitCode::from(64);
    };
    let Some(max_bytes) = max_bytes
        .to_str()
        .and_then(|s| s.parse().ok())
        .filter(|&n| n > 0)
    else {
        return ExitCode::from(64);
    };
    let result = if m == "--measure" && f == "--mesh-fd" {
        let Some(fd) = destination
            .to_str()
            .and_then(|s| s.parse().ok())
            .filter(|&n| n >= 3)
        else {
            return ExitCode::from(64);
        };
        run(src.as_ref(), measure.as_ref(), fd, limit, max_bytes)
    } else if (m == "--repair-report" || m == "--repair-fill-report") && f == "--output" {
        repair::run(
            src.as_ref(),
            measure.as_ref(),
            destination.as_ref(),
            m == "--repair-fill-report",
            limit,
            max_bytes,
        )
    } else {
        return ExitCode::from(64);
    };
    let (code, verdict, reason, triangles) = match result {
        Ok(n) => (0, "ok", "", n),
        Err(Error::Empty) => (3, "empty", "no_valid_faces", 0),
        Err(Error::Malformed) => (2, "unreadable", "stl_malformed", 0),
        Err(Error::Limit(n)) => (4, "too_complex", "triangle_limit", n),
        Err(Error::Io(err)) => {
            eprintln!("cad-stl: {err}");
            return ExitCode::FAILURE;
        }
    };
    let result = json!({"stage":"mesh", "verdict":verdict, "reason":reason,
                        "triangles":triangles, "load_fails":-1});
    println!("CADVERDICT {result}");
    ExitCode::from(code)
}

#[cfg(test)]
mod tests;
