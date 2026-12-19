# STEP transfer experiment

This standalone benchmark measures how long Open CASCADE takes to translate six STEP assemblies into boundary representations (B-reps). It runs in its own Linux image and leaves the CAD worker, API and model image unchanged.

See the [in-memory worker comparison](in-memory/README.md) for end-to-end timings, exact PNG and measurement checks and the separate thread lifecycle test.

## Why this calculation

108.step and 111.step have no PCURVE records. These curves describe edges in a surface's parameter space. A local CPU profile of the stock transfer put about 73% and 81% of samples respectively in stacks containing `ShapeFix_Edge::FixAddPCurve`. Much of that work went into the projection grid in [Extrema_GenExtPS](https://github.com/Open-Cascade-SAS/OCCT/blob/V8_0_1/src/ModelingData/TKGeomBase/Extrema/Extrema_GenExtPS.cxx). Curve reconstruction and shape repair remain enabled.

The [patch](grid.patch) divides the grid into independent rows. Each pass waits for the previous one to finish. The passes calculate distances to nodes, then edges, then faces. Each OCCT pool thread has its own surface adaptor and each row has its own scratch point. The sample coordinates, tolerances and final traversal order stay the same.

The experiment uses at most four threads. The cutoff of eight rows and more than 12,000 grid points is a heuristic for these fixtures. Smaller grids and other surface types use sequential evaluation.

## Reproduce

Run from the repository root with Python 3.11 or later and Docker BuildKit. The input hashes come from [models.tsv](../models.tsv). The commands grant the container user `nobody` read access to the six public fixtures in a fresh temporary directory. To reuse an existing read-only corpus, set `models` to its absolute path and skip the download and permission steps.

```sh
set -eu
models="$(mktemp -d)"
for id in 108 111 103 104 115 114; do
  python3 benchmarks/cad/run.py "$models" --fetch --start "$id" --count 1
  chmod 0644 "$models/$id.step"
done
chmod 0755 "$models"

docker build --target engine -t octoconv-cad-worker:model .
docker build -f benchmarks/cad/step-transfer/Dockerfile \
  -t octoconv-cad-worker:transfer-experiment benchmarks/cad
docker run --rm --network none --read-only --cpus=7 --memory=8g \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=256m -v "$models:/models:ro" \
  octoconv-cad-worker:transfer-experiment > transfer-results.tsv
python3 -B benchmarks/cad/step-transfer/test_transfer.py
```

The run checks all six file digests before processing anything. Each invocation must return a complete set of roots and a nonempty shape. Every binary B-rep must match the first stock result for that model byte for byte. Only use a completed run. The offline tests check the recorded results and exercise the failure paths.

The timing columns are in microseconds. The last two numeric columns count calls to the experimental grid evaluator and how many of those calls used multiple threads. The final two columns are SHA-256 digests of the original file and its binary B-rep.

## What the variants measure

- `stock` calls the libraries supplied by the model image.
- `serial` uses the experimental executable with a one-thread OCCT pool. This controls for the compiler and the modified translation unit.
- `parallel` runs that same executable with a four-thread pool.

The build pins the [OCCT 8.0.1 source archive](https://github.com/Open-Cascade-SAS/OCCT/tree/V8_0_1) by SHA-256 and links the experimental translation unit into the benchmark executable only. The ELF linker must resolve the relevant calls to that executable. The harness checks invocation counters on both heavy fixtures so a silent fallback cannot pass. The stock executable has no instrumentation, so both counters read zero there. The source archive, including its license and exception, and the changes are in the experimental image under `/opt/transfer`.

## Results

The [recorded run](results.tsv) used Linux arm64, seven CPUs and 8 GiB of memory. Each variant ran once per model per pass in a fresh process. The order rotated over three passes, with the model order reversed on the second pass. Times below are medians in seconds for `TransferRoots` and `OneShape`. The TSV records `ReadFile` separately. Neither time includes process startup, B-rep serialization, validation by the worker, tessellation, measurements or rendering.

| STEP | Stock | Serial | Parallel | Grids run in parallel per import |
| --- | ---: | ---: | ---: | ---: |
| 108.step | 4.080 | 4.038 | 2.631 | 1,137 |
| 111.step | 6.256 | 6.168 | 4.177 | 1,474 |
| 103.step | 1.027 | 1.041 | 1.064 | 0 |
| 104.step | 1.393 | 1.372 | 1.388 | 0 |
| 115.step | 0.577 | 0.562 | 0.578 | 0 |
| 114.step | 0.490 | 0.464 | 0.460 | 0 |

For 108.step the parallel median was 35.5% below stock and 34.8% below the single-thread control. For 111.step the reductions were 33.2% and 32.3%. All 54 serialized B-reps matched their respective stock references.

## Limits

The six fixtures exercise one library build and a limited set of surfaces. The timing differences on rows with zero parallel grids are controls. The benchmark cannot establish performance or geometry equivalence for other models. A worker integration would need to finish native threads before the existing measurement forks and preserve sandbox isolation, source colors, recovery and output validation.

A separate local check sent the saved B-reps through tessellation and rendering. Five of six outputs matched the pinned PNG and measurement digests. For 108.step, reloading the **stock** B-rep alone changed 92 pixels out of 1,638,400 and the minimum Y coordinate of body 126 by approximately 3.6 × 10⁻¹⁵ mm. This occurred without the grid patch. The check was outside this timing harness. Equal serialized B-reps establish equality at the transfer checkpoint only. The in-memory comparison avoids this serialization step.
