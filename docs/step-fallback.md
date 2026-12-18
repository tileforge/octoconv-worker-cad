# Verified STEP preview fallback

The regular model image uses Open CASCADE. Build the optional image on top of the model image from the same checkout to add a second tessellator for incomplete STEP previews.

```sh
docker build -t octoconv-cad-worker:model .
docker build -f Dockerfile.step -t octoconv-cad-worker:step .
```

Use `--build-arg MODEL_IMAGE=...` to change the base tag. The optional image sets `CAD_STEP_FALLBACK=1`. Set it to `0` to disable the retry. Startup with the retry enabled requires Landlock, a successful test on the embedded inch fixture and a denial on the same file outside the job directory. This is a worker setting. The API and measurement schema stay unchanged.

Only the optional image includes the unmodified [BREP_kernel 0.39.0](https://crates.io/crates/BREP_kernel/0.39.0) and its dependencies. The image copies crate notices to `/usr/local/share/doc/cad-step/licenses/`. Review the [upstream license](https://github.com/mmiscool/next.BREP.io_RUST_BREP_KERNEL/blob/master/LICENSE.md) before modifying the kernel or distributing this image.

## Acceptance checks

1. The original guard and Open CASCADE run first. Only a deliberate incomplete result after partial tessellation of a standard-quality STEP preview can trigger a retry. Draft and fine presets, source colors, per-body finishes, explicit STL export, IGES and STL previews retain their regular paths. Uniform material and finish settings work with the retry.
2. Open CASCADE must finish all root transfers. The only accepted reader failures are the two explicitly listed unquoted name diagnostics. Reject interrupted or over-budget meshes, loose faces outside solids, unknown or inconsistent units, nonpositive mass properties and invalid or open solids. Cap reference data at 1,024 occurrences. Discard partial triangulation before measuring the original geometry.
3. A separate sandbox runs Rust under the remaining mesh deadline and the same byte and triangle ceilings. The kernel must report the expected solid count without failed bodies or skipped sheets. The helper tessellates each solid separately. After rounding to VTK coordinates every undirected edge must occur twice with opposite directions.
4. The worker seals and checks the shared buffer. It compares occurrences in order. Each solid's Rust B-rep volume and area must match OCCT within 0.1%. Signed volume and area independently integrated from its actual display triangles must match OCCT within 1%. Each bound must agree within the smaller of 0.1 mm and 1% of the corresponding axis span, for each solid and for the assembly. These are screening tolerances for previews. They do not establish geometric equivalence. A differently ordered assembly can be refused.
5. On success the worker preserves OCCT measurements, including the declared unit, solid order and body boxes. Only the triangle count comes from the accepted replacement mesh. The usual VTK renderer and PNG validation still run. A failed check ends the job without a preview or measurement sidecar.

## Selective Open CASCADE retry

With the fallback enabled, one specific partial result gets a native retry before Rust. OCCT must report both a self-intersecting wire and a meshing failure, without any other failure flags. Only incomplete solids receive the fine preset. Complete occurrences retain their existing triangles. A short-lived Linux child inherits the already imported B-rep and sandbox. A kernel timer limits its meshing and topology work to two seconds. The helper skips the attempt if the remaining stage deadline cannot accommodate that limit, a one-second margin and a 30-second reserve. Reference measurement and Rust still share the original deadline. A scratch buffer keeps this attempt separate from the VTK output. The native attempt is limited to 250,000 triangles to bound the temporary arrays for edge sorting.

Only triangles with coincident vertices at display precision may be dropped, and every original face must retain triangles. The retry requires closed, consistently oriented edges for each solid. The worker discards the triangulation before computing the reference on the original CAD geometry. It checks the native buffer against each solid's volume, area and bounds and the overall bounds using the display tolerances above. A mismatch leaves the Rust retry available when the reference qualifies. The independent two-kernel analytic comparison still applies to Rust output.

On the Linux arm64 test worker, three warm realistic previews of 105.step had a median of 4.82 s, compared with 17.16 s on the previous Rust path. The 10 solid records and measurements matched. Tessellation changed from 55,024 to 29,670 triangles, so the PNG differs. The remaining four incomplete faces on 145.step still require Rust.

## Regression cases

Use the same six pinned files as the [300-model comparison](https://github.com/tileforge/octoconv-worker-cad/blob/74be6a4fee327f69bc2c780c7f140a7034f6aa89/benchmarks/cad/models.tsv). The integration test verifies the file hashes before processing them.

| File | Expected result |
| --- | --- |
| 101.step, 102.step | Entity limit enforced before meshing |
| 105.step | 10 solids, 61,987.1585 mm³ |
| 119.step | Refused because only 801 of 802 solids pass OCCT validation |
| 120.step | No verified replacement mesh |
| 145.step | 26 solids, 3,854,779.5949 mm³ |

The following example uses a Linux arm64 image. Adjust GOARCH for another target. The corpus directory should contain the six files named above. The startup check and tests run as the image's unprivileged user.

```sh
cargo test --locked --manifest-path cmd/cad-step/Cargo.toml
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -tags cadintegration -o step.test ./internal/convert
docker run --rm --network none --entrypoint /step.test \
  -v "$PWD/step.test:/step.test:ro" -v "$PWD/models:/models:ro" \
  -e CAD_STEP_CASES=/models octoconv-cad-worker:step \
  -test.run '^TestVerifiedStepCorpus$' -test.v -test.timeout 10m
docker run --rm --network none --entrypoint /opt/venv/bin/python \
  -v "$PWD/cmd/cad-worker/helper:/helpers:ro" octoconv-cad-worker:step \
  -IB /helpers/cad_step_reference_test.py
```

## Retry performance

The helper measures independent solids in the kernel's existing Rayon thread pool. It still tessellates and validates one solid at a time in input order, with one shared triangle budget. The release profile enables ThinLTO. This increases build time. For assemblies made entirely of solids, OCCT reuses the individual body bounds to compute the overall box. A loose edge or point still triggers a whole-shape calculation.

The following comparison uses the two recoverable files above. The baseline is `7ae6e64`. Each realistic result is the median of three end-to-end runs per version. Each technical result is one run. Times include the guard, the original OCCT attempt, reference measurements, Rust, VTK, dimensions and PNG validation.

| File | Mode | Before | After | Reduction |
| --- | --- | ---: | ---: | ---: |
| 105.step | realistic | 19.92 s | 17.16 s | 13.9% |
| 105.step | technical | 19.74 s | 16.92 s | 14.3% |
| 145.step | realistic | 13.65 s | 10.54 s | 22.8% |
| 145.step | technical | 13.49 s | 10.33 s | 23.4% |

All eight PNG pairs and the corresponding measurement documents matched byte for byte. This sample measures the fallback on these two assemblies only.

The [paired benchmark harness](https://github.com/tileforge/octoconv-worker-cad/blob/74be6a4fee327f69bc2c780c7f140a7034f6aa89/benchmarks/cad/paired.py) drove a preflighted worker in a Linux arm64 container with seven CPUs, 8 GiB RAM and two Mesa threads. Both versions used the same Go binary and the same image, with the candidate helpers mounted read-only for the optimized runs. Jobs ran serially in fresh directories. Version order alternated between realistic rounds. The input hashes, ISO view, 1280 px size and dimensions setting were identical.
