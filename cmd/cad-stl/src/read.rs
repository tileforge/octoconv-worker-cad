use crate::{Point, Triangle};
use std::io::{self, BufReader, Read, Seek, SeekFrom};

#[derive(Debug)]
pub enum Error {
    Empty,
    Malformed,
    Limit(usize),
    Io(io::Error),
}

impl From<io::Error> for Error {
    fn from(err: io::Error) -> Self {
        Self::Io(err)
    }
}

pub fn read(
    mut file: impl Read + Seek,
    max_bytes: u64,
    limit: usize,
) -> Result<Vec<Triangle>, Error> {
    let len = file.seek(SeekFrom::End(0))?;
    if len > max_bytes {
        return Err(Error::Malformed);
    }
    // A binary STL may also start with "solid". Only trust the record
    // count when it accounts for the entire file, including the header.
    if len >= 84 {
        file.seek(SeekFrom::Start(80))?;
        let mut count = [0; 4];
        file.read_exact(&mut count)?;
        let count = u32::from_le_bytes(count);
        if len == 84 + 50 * u64::from(count) {
            return binary(BufReader::new(file), count as usize, limit);
        }
    }
    file.rewind()?;
    let mut bytes = vec![0; len as usize];
    file.read_exact(&mut bytes)?;
    ascii(&bytes, limit)
}

fn binary(mut file: impl Read, count: usize, limit: usize) -> Result<Vec<Triangle>, Error> {
    if count == 0 {
        return Err(Error::Malformed);
    }
    if count > limit {
        return Err(Error::Limit(count));
    }
    let mut triangles = Vec::with_capacity(count);
    let mut record = [0; 50];
    for _ in 0..count {
        file.read_exact(&mut record)?;
        let mut face = [[0.; 3]; 3];
        // Ignore the supplied normal and the attribute field. VTK computes
        // normals from the original winding of the vertices.
        for (x, raw) in face
            .iter_mut()
            .flatten()
            .zip(record[12..48].as_chunks::<4>().0)
        {
            *x = f32::from_le_bytes(*raw) as f64;
            if !x.is_finite() {
                return Err(Error::Malformed);
            }
        }
        triangles.push(face);
    }
    Ok(triangles)
}

fn words(line: &[u8]) -> impl Iterator<Item = &[u8]> {
    line.split(|b| b.is_ascii_whitespace() || *b == 11)
        .filter(|w| !w.is_empty())
}

fn ascii(bytes: &[u8], limit: usize) -> Result<Vec<Triangle>, Error> {
    let mut triangles = Vec::new();
    let mut face = [Point::default(); 3];
    let mut vertices = 0;
    let mut facet_start = None;
    // A multiline STL reserves the entire solid header for its name.
    // Only a single-line file carries geometry on the header itself.
    let bytes = bytes.trim_ascii();
    let single_line = !bytes.iter().any(|&b| b == b'\r' || b == b'\n');
    let mut words = bytes
        .split(|&b| b == b'\r' || b == b'\n')
        .map(|line| match words(line).next() {
            Some(tag) if tag.eq_ignore_ascii_case(b"endsolid") => tag,
            Some(tag) if tag.eq_ignore_ascii_case(b"solid") && !single_line => tag,
            _ => line,
        })
        .flat_map(words);
    while let Some(word) = words.next() {
        if word.eq_ignore_ascii_case(b"facet") {
            if vertices != 0 || facet_start.is_some() {
                return Err(Error::Malformed);
            }
            facet_start = Some(triangles.len());
        } else if word.eq_ignore_ascii_case(b"endfacet") {
            if vertices != 0 || facet_start.take().map(|n| n + 1) != Some(triangles.len()) {
                return Err(Error::Malformed);
            }
        } else if word.eq_ignore_ascii_case(b"vertex") {
            for x in &mut face[vertices] {
                let raw = words.next().ok_or(Error::Malformed)?;
                *x = std::str::from_utf8(raw)
                    .ok()
                    .and_then(|s| s.parse().ok())
                    .ok_or(Error::Malformed)?;
                if !x.is_finite() || x.abs() > f32::MAX as f64 {
                    return Err(Error::Malformed);
                }
            }
            vertices += 1;
            if vertices == 3 {
                if triangles.len() == limit {
                    return Err(Error::Limit(limit + 1));
                }
                triangles.push(face);
                vertices = 0;
            }
        } else if word.eq_ignore_ascii_case(b"solid") || word.eq_ignore_ascii_case(b"endsolid") {
            if vertices != 0 || facet_start.is_some() {
                return Err(Error::Malformed);
            }
        } else if vertices != 0 && word.eq_ignore_ascii_case(b"endloop") {
            return Err(Error::Malformed);
        }
    }
    if triangles.is_empty() || vertices != 0 || facet_start.is_some() {
        return Err(Error::Malformed);
    }
    Ok(triangles)
}
