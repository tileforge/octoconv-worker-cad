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

## Paired results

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
