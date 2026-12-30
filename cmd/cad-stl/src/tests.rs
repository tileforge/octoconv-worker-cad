use super::*;
use std::io::Cursor;

fn tetra() -> Vec<Triangle> {
    let o = [0.; 3];
    let x = [1., 0., 0.];
    let y = [0., 1., 0.];
    let z = [0., 0., 1.];
    vec![[o, y, x], [o, x, z], [o, z, y], [x, y, z]]
}

fn binary(faces: &[Triangle]) -> Vec<u8> {
    let mut bytes = vec![0; 80];
    bytes[..5].copy_from_slice(b"solid");
    bytes.extend((faces.len() as u32).to_le_bytes());
    for face in faces {
        bytes.extend([0; 12]);
        for &x in face.as_flattened() {
            bytes.extend((x as f32).to_le_bytes());
        }
        bytes.extend([0; 2]);
    }
    bytes
}

#[test]
fn binary_requires_exact_length_and_obeys_both_limits() {
    let bytes = binary(&tetra());
    let n = bytes.len() as u64;
    let read = |size, limit| read::read(Cursor::new(&bytes), size, limit);
    assert_eq!(read(n, 4).unwrap(), tetra());
    assert!(matches!(read(n, 3), Err(Error::Limit(4))));
    assert!(read(n - 1, 4).is_err());
    assert!(read::read(Cursor::new(&bytes[0..bytes.len() - 1]), n, 4).is_err());
    assert!(read::read(Cursor::new(binary(&[])), n, 4).is_err());
}

#[test]
fn ascii_keeps_double_precision_and_accepts_multiple_solids() {
    let part = "SoLiD facet vertex\r\nFacet normal 0 0 1\nouter loop\nVeRtEx\t-0 0 0\nvertex 1.000000001 0 0\nvertex 0 +2e-2 0\nendloop\nendfacet\nendsolid facet vertex\n";
    let data = part.repeat(2);
    let read = |limit| read::read(Cursor::new(&data), 1024, limit);
    assert!(matches!(read(1), Err(Error::Limit(2))));
    let faces = read(2).unwrap();
    assert_eq!(faces.len(), 2);
    assert_eq!(
        measure::draft(&faces)["bbox"]["max"],
        json!([1.000000001, 0.02, 0.])
    );
}

#[test]
fn accepts_single_line_ascii_but_does_not_join_partial_solids() {
    let line = "solid box facet normal 0 0 1 outer loop vertex 0 0 0 vertex 1 0 0 vertex 0 1 0 endloop endfacet endsolid box\r\n";
    assert_eq!(read::read(Cursor::new(line), 1024, 1).unwrap().len(), 1);
    let broken =
        "solid a\nvertex 0 0 0\nendsolid a\nsolid b\nvertex 1 0 0 vertex 0 1 0\nendsolid b";
    assert!(matches!(
        read::read(Cursor::new(broken), 1024, 1),
        Err(Error::Malformed)
    ));
}

#[test]
fn rejects_partial_facets_and_out_of_range_vertices() {
    for s in [
        "",
        "solid box",
        "vertex 0 0",
        "vertex 0 0 0 endloop vertex 1 0 0 vertex 0 1 0",
        "facet vertex 0 0 0 vertex 1 0 0 vertex 0 1 0",
        "facet vertex 0 0 0 vertex 1 0 0 vertex 0 1 0 endfacet facet endfacet",
        "facet vertex 0 0 0 vertex 1 0 0 vertex 0 1 0 vertex 0 0 0 vertex 1 0 0 vertex 0 1 0 endfacet",
        "vertex 0 0 0 vertex 1 0 0 vertex 0 1 0 vertex 0 0",
    ] {
        assert!(matches!(
            read::read(Cursor::new(s), 1024, 4),
            Err(Error::Malformed)
        ));
    }
    for bad in ["NaN", "inf", "1e40", "-1e1000", "foo"] {
        let data = format!("vertex {bad} 0 0 vertex 1 0 0 vertex 0 1 0");
        assert!(matches!(
            read::read(Cursor::new(data), 1024, 4),
            Err(Error::Malformed)
        ));
    }
    for bad in [f64::NAN, f64::INFINITY] {
        let mut faces = tetra();
        faces[1][0][2] = bad;
        assert!(matches!(
            read::read(Cursor::new(binary(&faces)), 1024, 4),
            Err(Error::Malformed)
        ));
    }
}

#[test]
fn measures_closed_shells_far_from_the_origin() {
    let mut faces = tetra();
    faces[0][0][0] = -0.;
    let mut distant = tetra();
    for x in distant.as_flattened_mut().as_flattened_mut() {
        *x += 1e10;
    }
    faces.extend(distant);
    let d = measure::draft(&faces);
    assert_eq!(d["mesh_findings"], json!([]));
    assert_eq!(d["volume"], 1. / 3.);
    assert!((d["area"].as_f64().unwrap() - 3. - 3f64.sqrt()).abs() < 1e-12);
}

#[test]
fn inward_mixed_and_flat_shells_withhold_measurements() {
    let mut faces = tetra();
    for tri in &mut faces {
        tri.swap(0, 1);
        for p in tri {
            p[0] = 2. * p[0] + 10.;
        }
    }
    assert_eq!(measure::draft(&faces)["null_reason"], "negative_volume");
    faces.extend(tetra());
    let mixed = measure::draft(&faces);
    assert_eq!(mixed["null_reason"], "stl_ambiguous_shells");
    assert!(mixed["volume"].is_null() && mixed["area"].is_null());
    let side = tetra()[0];
    assert_eq!(
        measure::draft(&[side, [side[0], side[2], side[1]]])["null_reason"],
        "invalid_solid"
    );
}

#[test]
fn reports_each_defect_once_in_wire_order() {
    let mut faces = tetra();
    faces.push([[0.; 3]; 3]);
    let d = measure::draft(&faces);
    assert_eq!(d["null_reason"], "stl_not_watertight");
    assert_eq!(d["mesh_findings"], json!([]));
    faces[0].swap(1, 2);
    assert_eq!(
        measure::draft(&faces)["mesh_findings"],
        json!(["stl_unoriented"])
    );
    faces.push([[0.; 3], [1., 0., 0.], [2., 2., 2.]]);
    let d = measure::draft(&faces);
    assert_eq!(
        d["mesh_findings"],
        json!(["stl_open", "stl_non_manifold", "stl_unoriented"])
    );
    assert!(d["area"].is_null() && d["volume"].is_null());
}

#[test]
fn multiline_solid_names_never_define_facets() {
    for name in [
        "endfacet",
        "my ENDFACET part",
        "facet normal vertex endfacet",
    ] {
        let text = format!(
            "solid {name}\r\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid {name}\r\n"
        );
        assert_eq!(read::read(Cursor::new(text), 1024, 1).unwrap().len(), 1);
    }
}

#[test]
fn repair_cleans_faces_preserves_vertices_and_writes_normals() {
    let mut faces = tetra();
    let mut repeated = faces[0];
    repeated.swap(1, 2);
    faces.push(repeated);
    faces.push([[0.; 3], [1.; 3], [2.; 3]]);
    faces[2].swap(1, 2);
    let report = repair::repair(&mut faces, false, 100).unwrap();
    assert_eq!(faces, tetra());
    assert_eq!(report["before"]["triangles"], 6);
    assert_eq!(report["removed_duplicates"], 1);
    assert_eq!(report["removed_degenerate"], 1);
    assert_eq!(report["flipped_faces"], 1);
    assert_eq!(report["review_required"], false);
    assert_eq!(report["after"]["triangles"], 4);
    let mut out = Vec::new();
    repair::write_stl(&mut out, &faces).unwrap();
    assert_eq!(f32::from_le_bytes(out[92..96].try_into().unwrap()), -1.);
    let mut reread = read::read(Cursor::new(out), 1000, 4).unwrap();
    assert_eq!(reread, tetra());
    let again = repair::repair(&mut reread, false, 4).unwrap();
    assert_eq!(again["flipped_faces"], 0);
    assert_eq!(again["before"], again["after"]);
}
#[test]
fn repair_flips_one_inverted_shell_but_preserves_nested_cavities() {
    let mut inverted = tetra();
    for f in &mut inverted {
        f.swap(1, 2)
    }
    let mut nested = tetra();
    for mut f in inverted.clone() {
        for v in f.as_flattened_mut() {
            *v = *v * 0.25 + 0.1;
        }
        nested.push(f);
    }
    let report = repair::repair(&mut inverted, false, 10).unwrap();
    assert_eq!(inverted, tetra());
    assert_eq!(report["flipped_faces"], 4);
    let report = repair::repair(&mut nested, false, 10).unwrap();
    assert_eq!(report["flipped_faces"], 0);
    assert_eq!(report["after"]["null_reason"], "stl_ambiguous_shells");
    assert_eq!(report["review_required"], true);
}
#[test]
fn repair_preserves_open_boundaries_unless_requested() {
    let mut faces = tetra();
    faces.pop();
    let report = repair::repair(&mut faces, false, 4).unwrap();
    assert_eq!(report["review_required"], true);
    assert_eq!(report["after"]["open_edges"], 3);
    assert_eq!(report["filled_holes"], 0);
    assert!(matches!(
        repair::repair(&mut faces, true, 3),
        Err(Error::Limit(4))
    ));
    let report = repair::repair(&mut faces, true, 4).unwrap();
    assert_eq!(report["review_required"], false);
    assert_eq!(report["filled_holes"], 1);
    assert_eq!(report["after"]["open_edges"], 0);
    let mut isolated = vec![tetra()[0]];
    let report = repair::repair(&mut isolated, true, 10).unwrap();
    assert_eq!(report["filled_holes"], 0);
    assert_eq!(report["review_required"], true);
}
#[test]
fn repair_refuses_ambiguous_or_collapsed_geometry() {
    let mut faces = tetra();
    faces.push([[0.; 3], [1., 0., 0.], [0., 0., 2.]]);
    let original = faces.clone();
    let report = repair::repair(&mut faces, true, 10).unwrap();
    assert_eq!(faces, original);
    assert_eq!(report["after"]["non_manifold_edges"], 1);
    assert_eq!(report["review_required"], true);
    assert!(matches!(
        repair::repair(&mut vec![[[0.; 3]; 3]], false, 10),
        Err(Error::Empty)
    ));
    let mut tiny = vec![[[1., 0., 0.], [1.000000001, 0., 0.], [0., 1., 0.]]];
    assert!(matches!(
        repair::repair(&mut tiny, false, 10),
        Err(Error::Malformed)
    ));
}

#[test]
fn repair_does_not_cap_a_four_vertex_loop_or_count_new_faces_as_edits() {
    let mut tetra = tetra();
    tetra.pop();
    let r = repair::repair(&mut tetra, true, 4).unwrap();
    assert_eq!(r["filled_holes"], 1);
    assert_eq!(r["flipped_faces"], 0);
    let a = [0., 0., 0.];
    let b = [1., 0., 0.];
    let c = [1., 1., 0.];
    let d = [0., 1., 0.];
    let mut square = vec![[a, b, c], [c, d, a]];
    let r = repair::repair(&mut square, true, 100).unwrap();
    assert_eq!(r["filled_holes"], 0);
    assert_eq!(r["after"]["open_edges"], 4);
}
