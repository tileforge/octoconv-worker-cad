# CAD preview benchmark

The [input manifest](models.tsv) pins 300 different files with SHA-256 digests, original paths and byte counts. The first 100 retain their original identifiers and checksums. The [paired results](results-300.tsv) contain one technical and one realistic attempt per file, including failures. Model files stay upstream.

See the [experimental Rust mesh comparison](rust/README.md) for a second geometry implementation using this corpus and the same VTK renderer.

## Inputs

| Source | STEP | STL | IGES |
| --- | ---: | ---: | ---: |
| [FreeCAD Library](https://github.com/FreeCAD/FreeCAD-library/tree/544a254e090eaf7bfbb6a9b69e249dc0d3d29d67) | 135 | 100 | 2 |
| [Open CASCADE test data](https://github.com/a-betenev/opencascade-dataset/tree/d78a7a9e6de57699261fa03641ec1b5bafac39a1) | 15 | 0 | 48 |
| Total | 150 | 100 | 50 |

The files total 452,759,388 bytes. The sample intentionally includes regression cases and difficult assemblies. Success rates describe this corpus. Three additional exports were set aside as controls. Two exports repeated NIST cases 124.step and 130.step. A third repeated OCC17026, yielding the same PNGs and measurements as 287.iges in both modes. Slots 126, 132 and 288 use an anti-backlash nut, a sliding door and a cone instead. No failing model was removed.

Large STEP means at least 5,000,000 bytes. The large assembly subset also requires at least ten occurrences of the STEP token `NEXT_ASSEMBLY_USAGE_OCCURRENCE` (column `nauo`). This is a proxy for assembly structure. A flattened board can have many solids without any such references. The `solids` column comes from the actual measurements.

## First STEP preview

The separate [OCCT projection grid experiment](step-transfer/README.md) measures the transfer step alone on the same six fixtures. It runs outside the worker and compares binary B-reps before meshing.

The [36 sequential attempts](step-first-preview.tsv) compare `58bbe38` with the same helper running measurement and meshing together. Each version used the same preflighted Linux arm64 image, a seven-CPU quota, 8 GiB of memory, software rendering and two Mesa threads. The STEP fallback was enabled. Each job received its own input copy and output directory. Requests omitted the cache scope, so every render imported the entire STEP file. The times cover guard, mesh, measurements, render and image checks. They exclude process preflight and network transfer.

Use the six pinned files in the order below, reversing the file order on the second run. Run one job at a time, three times per version, with realistic shading, 1280 px, dimensions enabled, a millimetre unit fallback, and default quality and view. Compare the median wall time for each file and check the input, image and measurements digests.

| STEP | Solids | Baseline (s) | Overlap (s) | Time saved |
| --- | ---: | ---: | ---: | ---: |
| 108 | 138 | 12.951 | 9.915 | 23.4% |
| 111 | 82 | 10.144 | 9.496 | 6.4% |
| 103 | 51 | 6.115 | 4.965 | 18.8% |
| 104 | 219 | 4.977 | 4.699 | 5.6% |
| 115 | 53 | 4.861 | 3.965 | 18.4% |
| 114 | 140 | 2.494 | 2.371 | 4.9% |

All six runs per file produced the same PNG and measurements digests. The sum of the six medians fell from 41.54 to 35.41 seconds (14.8%). The largest sample of cgroup v2 `anon + shmem`, collected every 40 ms across all three runs per version, was 515.2 MiB for the baseline and 499.8 MiB for the overlapping implementation. This excludes file cache and kernel memory. A separate profile of 111.step spent 6.26 seconds translating the STEP entities into OCCT shapes before either parallel task could start.

## STEP assembly timing and IGES coverage

The [paired results](assembly-300.tsv) cover all 300 pinned inputs at 1280 px with dimensions, default view and default quality. The test combined `cee885d` with #38 (`2072c2d`), #39 (`c6fc07e`), #40 (`85cc7b2`), #41 (`1562823`), #43 (`5dbac59`), #44 (`11f41af`) and #45 (`6da7728`). The optional STEP fallback was enabled. Three warm workers per mode shared a Linux ARM64 container limited to seven CPUs and 8 GiB. The final wire check reran both modes for 257, 264 and 292 after the planar bounds correction. The table uses those six replacement attempts.

| Format | [Previous](iges-300.tsv) | Technical | Realistic | Inputs |
| --- | ---: | ---: | ---: | ---: |
| STEP | 146 | 146 | 146 | 150 |
| STL | 100 | 100 | 100 | 100 |
| IGES | 44 | 46 | 46 | 50 |
| All | 290 | 292 | 292 | 300 |

All 580 previously successful attempts kept both their PNG and measurement hashes. All 292 successful inputs have the same measurement digest across modes. There were no intermediate STL files. The additional previews cover a verified closed contour (264.iges, 177 segments) and a surface model with two hidden, unbounded reference planes (280.iges, 13 bounded faces, 271 triangles). Neither has a measured volume or area.

The two modes still reject the same eight inputs. STEP 101 and 102 exceed the entity limit. STEP 119 lacks a valid reference for every solid and STEP 120 has import and mesh errors. IGES 253 and 258 contain invalid unmeshed faces. IGES 257 has incomplete transfer. IGES 293 lacks adequate coverage for an overview. No alternate camera was forced for these results.

### Isolated STEP timings

The [36 measurements](step-assembly-timing.tsv) compare the original helper from `cee885d` with parallel measurements from #43. Each version processed six realistic previews sequentially in the same Linux image and CPU budget, three runs per file. The second run reversed file order and tested the candidate first. The values below are median end-to-end times. This experiment isolates the helper from contention between concurrent jobs in the full corpus run.

| STEP | Solids | Original (s) | Parallel (s) | Reduction |
| --- | ---: | ---: | ---: | ---: |
| 108 | 138 | 24.11 | 15.52 | 35.6% |
| 111 | 82 | 16.02 | 11.95 | 25.4% |
| 103 | 51 | 8.33 | 6.45 | 22.6% |
| 104 | 219 | 6.34 | 5.44 | 14.2% |
| 115 | 53 | 7.02 | 6.50 | 7.4% |
| 114 | 140 | 2.72 | 2.59 | 4.6% |

The sum of the six medians fell from 64.53 to 48.45 seconds (24.9%). For each model all six PNGs and measurement documents matched. The corpus table's `peak_kib` sums process RSS, counting copy-on-write pages repeatedly. In the isolated experiment, sampling `anon + shmem` from cgroup v2 memory.stat every 40 ms gave peak values of 414.0 and 397.9 MiB for the original helper and 489.8 and 485.9 MiB for the candidate in runs two and three. These figures exclude file cache and kernel memory.

## IGES recovery

The [600 attempts](iges-300.tsv) use worker `cee885d` plus the [camera retry](https://github.com/tileforge/octoconv-worker-cad/pull/38), [draft mesh retry](https://github.com/tileforge/octoconv-worker-cad/pull/39), [small surface refinement](https://github.com/tileforge/octoconv-worker-cad/pull/40) and [curve rendering](https://github.com/tileforge/octoconv-worker-cad/pull/41). The optional STEP fallback was enabled for both the previous verified run and this run.

| Input | Previous | New | Total |
| --- | ---: | ---: | ---: |
| STEP | 146 | 146 | 150 |
| STL | 100 | 100 | 100 |
| IGES | 38 | 44 | 50 |
| All | 284 | 290 | 300 |

Both modes accepted the same 290 inputs. All 290 measurement documents matched across modes. The SHA-256 digests of the measurement documents for all 284 previous successes matched the verified run below. These six additional previews have unavailable volume and area. The worker does not infer mass properties from a drawing, an open surface or an invalid solid.

| Recovered IGES | Result |
| --- | --- |
| 255 | All 771 faces, including two small surfaces of revolution |
| 267 | 6,100 triangles after the standard mesh timed out. OCCT reports an invalid solid. |
| 276, 282, 286 | One additional axial view passed the normal surface checks. |
| 292 | 1,266 line segments, zero triangles. The new `segments` column counts line primitives. |

Six IGES inputs stayed rejected. The missing faces in 253 and 258 include invalid surfaces. The import of 257 has reader errors and incomplete transfer. In 280 two unbounded planes have no finite trim. The outline of 264 and the projection of 293 failed the 1280 px visibility check. A separate 256 px trial of 264 passed. The STEP refusals were 101, 102, 119 and 120.

This run used the curve renderer at `1562823` with `--default-view` and omitted `quality`. At that revision the initial view was isometric for surfaces and axial for wire drawings. The current worker uses the manifest default `iso` for both. To reproduce the original wire projection with the current worker, explicitly select `view=auto` on the wire inputs. The earlier comparison pins `iso`. The standard image alone cannot reproduce the two STEP fallback results. Build the [optional image](../../docs/step-fallback.md) for the combined test.

The run used 1280 px previews with dimensions, software Mesa and Linux arm64. The two modes ran concurrently in one container sharing seven CPUs and 8 GiB across three preflighted processes per mode. The three inputs without faces (257, 264, 292) were rerun after tightening curve sampling. Their final records replace the original six attempts, with unchanged acceptance and measurement hashes. Concurrent timings do not measure serial latency. A camera retry occurs during the judge stage. Its time is included in `judge_us`.

## Verified fallback and rendering regression run

The [new per-attempt results](verified-300.tsv) cover the same inputs as the original run below. The candidate combines [worker main at fa1bd07](https://github.com/tileforge/octoconv-worker-cad/commit/fa1bd07b8959930da4aa722ae889804f3724611b), [selective STEP remeshing](https://github.com/tileforge/octoconv-worker-cad/pull/33), [dimension layout](https://github.com/tileforge/octoconv-worker-cad/pull/34) and [contact shadows](https://github.com/tileforge/octoconv-worker-cad/pull/35). The optional STEP fallback was enabled.

| Format | Original successes | Candidate successes | Inputs |
| --- | ---: | ---: | ---: |
| STEP | 144 | 146 | 150 |
| STL | 100 | 100 | 100 |
| IGES | 38 | 38 | 50 |
| Total per mode | 282 | 284 | 300 |

Both modes accepted the same files, with byte-identical measurement documents across modes. No previously successful input failed. OCCT recovered 105.step by refining just the incomplete solid. The Rust retry recovered 145.step. The other 16 failures remained, including the 324 s mesh timeout on 267.iges. The pinned STEP entity limits still rejected 101.step and 102.step.

The [archived measurements](rust/comparison.tsv) provide a numerical check on all 282 common successes. Unit labels, solid counts and volume availability matched. Where volume was present, the maximum relative difference was below 1.2 × 10⁻¹³. Do not expect matching historical file hashes. Measurement JSON changed on 129 models. Counts of triangles changed on 14 STEP and 13 IGES inputs. The historical table does not contain all original body boxes or areas.

The coverage run used Linux arm64, software Mesa, 1280 px isometric views with dimensions and standard mesh quality. The Go benchmark and helpers were built from the combined changes. Each mode used three preflighted worker processes in its own container with seven CPUs and 8 GiB RAM. The two containers overlapped. Jobs took the next input in descending byte order. Peak RSS samples cover a single worker session. Concurrent wall times are unsuitable for latency comparisons with the serial baseline. Use the serial procedure below for isolated comparisons.

### Separate realistic timing checks

| Model | Previous fallback median | Candidate median | Candidate runs in seconds |
| --- | ---: | ---: | --- |
| 105.step | 17.16 s | 4.82 s | 4.85, 4.82, 4.81 |
| 145.step | 10.54 s | 10.71 s | 10.71, 10.65, 10.88 |

These jobs ran one at a time after preflight in a separate container. The initial timing checks overlapped the last IGES timeouts. The 105.step numbers above come from a repeat after adding a separate two-second deadline for selective remeshing. Both 1280 px PNGs and measurement documents for 105.step still matched the archived run. The subsequent thumbnail clearance fix leaves the configured 1280 px stroke clearance unchanged. They include the initial OCCT attempt, reference checks, fallback, rendering, annotation and PNG validation. The previous medians are from the [STEP fallback benchmark](../../docs/step-fallback.md). Treat the small timing change on 145.step as inconclusive. Three executions per file do not establish a general performance guarantee.

## Original paired results

Worker [6fa5da5](https://github.com/tileforge/octoconv-worker-cad/commit/6fa5da59cedd406fca9eca747fbdd8bcc22fc903) ran serially on Linux arm64 with a seven-CPU limit, 8 GiB of memory, two Mesa threads, software rendering and job directories on tmpfs. Preflight ran once per batch. Each attempt used a fresh job directory, standard mesh quality for STEP and IGES, an isometric camera, white background, 1280 × 1280 PNG, dimensions and default steel. The unit fallback was millimetres. Odd input numbers ran technical first, even numbers realistic first.

| Input | Mode | Success | Median s | P95 s | Peak RSS MiB | PNG KiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| All | technical | 282/300 | 1.115 | 3.617 | 300.4 | 120.3 |
| All | realistic | 282/300 | 1.238 | 3.798 | 308.6 | 194.0 |
| Original 100 | technical | 100/100 | 0.914 | 1.572 | 299.6 | 120.5 |
| Original 100 | realistic | 100/100 | 1.092 | 1.709 | 307.5 | 191.5 |
| STEP | technical | 144/150 | 1.255 | 5.463 | 307.0 | 124.2 |
| STEP | realistic | 144/150 | 1.384 | 5.550 | 309.2 | 202.6 |
| STL | technical | 100/100 | 0.536 | 0.665 | 297.4 | 117.9 |
| STL | realistic | 100/100 | 0.677 | 0.911 | 308.6 | 188.3 |
| IGES | technical | 38/50 | 1.138 | 4.304 | 300.1 | 111.8 |
| IGES | realistic | 38/50 | 1.266 | 4.384 | 302.4 | 172.2 |
| Large STEP | technical | 14/19 | 5.874 | 28.910 | 405.8 | 216.6 |
| Large STEP | realistic | 14/19 | 5.897 | 29.159 | 410.5 | 301.4 |
| Large assemblies | technical | 5/6 | 9.234 | 28.910 | 397.7 | 171.9 |
| Large assemblies | realistic | 5/6 | 13.875 | 29.159 | 405.9 | 250.4 |

Durations include the production converter, from input validation through writing the PNG and measurements. They exclude preflight, file staging, verification by the harness and network transfer. The 95th percentile uses nearest rank. Timing and size summaries include only files that succeeded in both modes. There is one attempt per combination, so individual timings include run-to-run noise.

- `peak_kib` sums resident memory across the worker process and its helpers in one Linux session at roughly 10 ms intervals. It can miss short peaks, count shared pages more than once and include retained Go memory. The table shows the median of these peaks.
- `guard_us`, `mesh_us`, `render_us` and `judge_us` are microseconds between production stage notifications. Mesh includes import, tessellation, geometric checks and measurements. Render includes VTK and its temporary PNG. Judge includes content checks, annotation, final encoding and the measurements file.
- A dash means unavailable or inapplicable. SHA-256 covers the final PNG and the entire measurements JSON separately. PNG hashes are specific to this run's graphics stack.

Both modes succeeded on the same 282 files. For every successful pair the entire measurements JSON matched byte for byte. Failures also matched across the two modes.

| Failure | Files | Inputs |
| --- | ---: | --- |
| `entities_over_cap` | 2 | `101.step`, `102.step` |
| `mesh_status` | 8 | `105.step`, `119.step`, `120.step`, `145.step`, `253.iges`, `255.iges`, `258.iges`, `280.iges` |
| `no_shape` | 1 | `257.iges` |
| `no_triangles` | 2 | `264.iges`, `292.iges` |
| `mesh timeout` | 1 | `267.iges` |
| `image check J4` | 3 | `276.iges`, `282.iges`, `293.iges` |
| `image check J2` | 1 | `286.iges` |

- The two largest boards hit the existing 754,762 STEP entity ceiling before tessellation. Model 033.step, which failed in the original benchmark, passed in both modes.
- Model 267.iges reached the 324-second mesh deadline twice. A separate lower-resolution mesh trial with `quality=draft` produced a 6,100-triangle preview in both modes. The worker marked the solid invalid and returned null volume and area. This trial does not replace the two default results.
- On 108.step (138 solids) the realistic run spent 27.58 s in the mesh stage and 1.42 s in VTK. The mesh stage includes measurements. A separate diagnostic found that computing bounds, validating solids and integrating volumes and areas accounted for approximately 15 s on this input.
- In separate diagnostic trials, automatic camera selection recovered 282.iges and 286.iges in both modes. The two other failed image checks persisted. These trials are excluded from the isometric results.
- Valid geometry and a nonempty PNG do not ensure legible annotations. On 104.step (219 solids) some dimension lines cross visible components.

## Reproduce

Run the fetch step on a networked machine with Python 3.11 or newer. It checks lengths and SHA-256 before saving downloaded data and verifies existing files. An interrupted download can be resumed by repeating the command. Build for the model container's architecture.

```sh
python3 -B benchmarks/cad/run.py models --fetch
python3 -B -m unittest discover -s benchmarks/cad
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o cadbench ./benchmarks/cad
```

Mount the inputs, benchmark scripts and binary read-only in the corresponding model image. Use the normal unprivileged user with Landlock and the CAD helpers on PATH. The results directory must be writable and each log path must be new.

```sh
python3 -B /bench/paired.py /models --tool /cadbench --output /results/run.jsonl
python3 -B /bench/report.py /results/run.jsonl --output /results/run.tsv
```

Use `--keep /results/png` to retain images. For shorter runs use `--start N --count K` (one-based rows). Pass all disjoint JSONL batches to `report.py` together. It rejects missing and duplicate attempts and checks measurement equality between modes. The published run used separate warm starts for rows 1–100, 103–118, 101–102 and 119–300, with the three replacement inputs in their own batches. Separate diagnostic trials are excluded from the table. Some diagnostics ran on the same host during the 267.iges timeout.

For an isolated assembly comparison, filter the manifest on `bytes` and `nauo` before analysing the results. Both modes use the same source hashes, so another backend can reuse the same inputs and report on the same matched set. Keep its process startup and tessellation settings explicit.

## Historical 100-file run

[Original measurements](results.tsv) use the first 100 inputs only. That harness launched a fresh worker process for every attempt and measured cold shader startup. Use its numbers only as historical context because the timing boundaries differ. For the original instructions and summary see the [100-file benchmark](https://github.com/tileforge/octoconv-worker-cad/blob/6fa5da59cedd406fca9eca747fbdd8bcc22fc903/benchmarks/cad/README.md). The single-job CLI is preserved. Use `run.py --count 100` with the original arguments to limit it to the original sample.

## STEP regression check

With the verified corpus and current helpers mounted as above, run
`python3 /bench/check_mesh.py /models` to check that the standard preview of
033.step yields a complete mesh and respects its triangle limit.
