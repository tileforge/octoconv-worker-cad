# CAD preview benchmark

The corpus contains 50 STEP and 50 STL files from [FreeCAD Library](https://github.com/FreeCAD/FreeCAD-library/tree/544a254e090eaf7bfbb6a9b69e249dc0d3d29d67). [models.tsv](models.tsv) pins paths and SHA-256 digests. The selection samples different folders round-robin with distinct file hashes and stems. The 100 files cover 11 categories and range from 5,484 to 2,969,648 bytes. The sample covers small and medium parts.

## Results

The baseline is the realistic renderer at `be62072`. Both candidate modes use `7bec40b`. [The individual measurements](results.tsv) include every attempt.

| Renderer | Input | Matched files | Median s | P95 s | Median peak MiB | Median PNG KiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| before | STEP | 49 | 1.778 | 2.795 | 286.9 | 192.7 |
| realistic | STEP | 49 | 1.885 | 2.901 | 287.3 | 188.5 |
| technical | STEP | 49 | 1.653 | 2.562 | 278.3 | 112.8 |
| before | STL | 50 | 1.158 | 1.377 | 287.4 | 187.7 |
| realistic | STL | 50 | 1.244 | 1.557 | 287.4 | 182.4 |
| technical | STL | 50 | 0.952 | 1.074 | 273.8 | 102.8 |
| before | ALL | 99 | 1.455 | 2.162 | 287.1 | 191.0 |
| realistic | ALL | 99 | 1.663 | 2.281 | 287.4 | 187.1 |
| technical | ALL | 99 | 1.188 | 1.909 | 276.7 | 105.9 |

Each variant rendered 99 of 100 files. Model `033.step` returned `mesh_status` during triangulation on both revisions. The table compares only common successes. The new realistic PNGs were smaller on all 99 common successes and used 2.5% fewer bytes in total. Median realistic time increased by 106 ms on STEP and 86 ms on STL. With one run per file, small differences include scheduling and cache effects. The new paths produced the same reported extents (rounded to six decimal places) and volume values as the baseline on every common success. The new runs left no intermediate STL in the job directory.

Each file ran once per variant with a fresh process and job directory after a warm-up. Jobs ran serially on Linux arm64 with a seven-CPU limit, 8 GiB memory limit, two Mesa threads, software rendering and tmpfs. The baseline alternated with a separate reference run. Only OctoConv results are included here. Candidate modes ran in separate batches. Each preview was 1280 × 1280, isometric, on white with dimensions and assumed millimeters for STL. Times include process startup, geometry, rendering, labels, validation and output encoding. They exclude Docker startup, input staging and transport. Peak RSS sums processes in one session at roughly 5 ms intervals and can double-count shared pages. P95 uses nearest rank.

## Reproduce

Run the fetch command once on a networked machine with Python 3.11 or later. Build the runner for the model container's architecture.

```sh
python3 benchmarks/cad/run.py models --fetch
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o cadbench ./benchmarks/cad
```

Mount the verified models and benchmark directory read-only in a matching CAD model image. Run as the worker user with the normal helper binaries on PATH, Landlock available, and a writable results directory. Each output path must be new.

```sh
python3 /benchmarks/cad/run.py /models --tool /cadbench --output /results/realistic.jsonl
python3 /benchmarks/cad/run.py /models --tool /cadbench --mode technical --output /results/technical.jsonl
```

To repeat the baseline, copy the same runner sources into a checkout of `be62072` and use that checkout's worker and helper binaries. The runner invokes the production converter directly. Errors appear in the JSON lines and are excluded from latency comparisons.

## STEP regression check

The recorded results predate the retry for partial STEP meshes. With the verified
corpus and current helpers mounted as above, run
`python3 /benchmarks/cad/check_mesh.py /models` to check that the standard
preview of 033.step yields a complete mesh and respects its triangle limit.
