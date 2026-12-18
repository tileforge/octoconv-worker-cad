//! Input unit labels for the benchmark. The kernel already emits millimetres.
//! Fall back to the caller's mm assumption when a declaration is ambiguous.
type Unit = (&'static str, f64);

pub fn declared(format: &str, text: &str) -> Option<Unit> {
    if format == "step" {
        step(text)
    } else {
        iges(text)
    }
}

fn step(text: &str) -> Option<Unit> {
    // Resolve only length units referenced by presentation contexts. In
    // particular an inch file usually also defines the conversion base (mm).
    let mut unit = None;
    for ctx in text.split("GLOBAL_UNIT_ASSIGNED_CONTEXT").skip(1).take(8) {
        let refs = ctx.split_once(')')?.0;
        for r in refs.split('#').skip(1) {
            let id = r.split(|c: char| !c.is_ascii_digit()).next()?;
            if id.is_empty() {
                continue;
            }
            let tag = format!("#{id}");
            let Some(entry) = text
                .match_indices(&tag)
                .find_map(|(i, _)| text[i + tag.len()..].trim_start().strip_prefix('='))
            else {
                continue;
            };
            let entity = entry.split_once(';')?.0;
            if !entity.contains("LENGTH_UNIT") {
                continue;
            }
            let s: String = entity
                .chars()
                .filter(|c| !c.is_ascii_whitespace())
                .map(|c| c.to_ascii_uppercase())
                .collect();
            let found = if s.contains("CONVERSION_BASED_UNIT('INCH'")
                || s.contains("CONVERSION_BASED_UNIT('IN'")
            {
                ("inch", 25.4)
            } else if s.contains("SI_UNIT(.MILLI.,.METRE.)") {
                ("mm", 1.)
            } else if s.contains("SI_UNIT(.CENTI.,.METRE.)") {
                ("cm", 10.)
            } else if s.contains("SI_UNIT($,.METRE.)") {
                ("m", 1000.)
            } else {
                return None;
            };
            if unit.is_some() && unit != Some(found) {
                return None;
            }
            unit = Some(found);
            break;
        }
    }
    unit
}

fn iges(text: &str) -> Option<Unit> {
    // Global parameter 14 is the unit flag. Hollerith strings may contain
    // separators, so skipping to the fourteenth comma is not sufficient.
    let mut g = Vec::new();
    for row in text.lines().take(4096) {
        let bytes = row.as_bytes();
        match bytes.get(72) {
            Some(b'G') => g.extend_from_slice(&bytes[..72]),
            Some(b'D') => break,
            _ => {}
        }
    }
    let delim = if g.starts_with(b"1H") {
        *g.get(2)?
    } else {
        b','
    };
    let mut rest = g.as_slice();
    for field in 1..=14 {
        let n = rest.iter().take_while(|c| c.is_ascii_digit()).count();
        let end = if n > 0 && rest.get(n) == Some(&b'H') {
            let len = std::str::from_utf8(&rest[..n])
                .ok()?
                .parse::<usize>()
                .ok()?;
            (n + 1).checked_add(len)?
        } else {
            rest.iter().position(|c| *c == delim)?
        };
        if field == 14 {
            return match std::str::from_utf8(rest.get(..end)?).ok()?.trim() {
                "1" => Some(("inch", 25.4)),
                "2" => Some(("mm", 1.)),
                "6" => Some(("m", 1000.)),
                "10" => Some(("cm", 10.)),
                _ => None,
            };
        }
        if rest.get(end) != Some(&delim) {
            return None;
        }
        rest = &rest[end + 1..];
    }
    None
}
