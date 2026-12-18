# Rust mesh experiment

This is a benchmark helper for the [300-file corpus](../README.md). It substitutes one executable, `cad-mesh`, in a disposable Linux container. There is no new API setting, production dependency or automatic fallback.

## What changes

| Stage | Stock | Experiment |
| --- | --- | --- |
| Job, input limits and confinement | Go, CAD guard, Landlock | Same |
| STEP / IGES | Open CASCADE through OCP | Rust [BREP_kernel 0.39.0](https://docs.rs/crate/BREP_kernel/0.39.0) |
| STL | Python / NumPy | Native Rust parser from the kernel crate and Rust shell checks |
| Mesh handoff | Sealed f32 triangles in memory | Same |
| Preview | VTK, software Mesa, dimensions and PNG checks | Same |

Both variants use a separate helper process for each geometry job. Mesh-stage time includes process startup, decoding, tessellation, mass properties, bounds, buffer transfer and validation. Changing the implementation changes the algorithms as well as the language. There is no basis for attributing the difference to Rust alone.

## Results

Both implementations rendered 253 common inputs in each mode. The stock worker rendered 29 more inputs the prototype could not handle. Five cases succeeded only with Rust. Both failed on the remaining 13. All 516 Rust PNGs decoded correctly and each successful model produced the same measurement document in technical and realistic modes.

Times below are in seconds. Mesh columns are medians. Success counts include every attempted input. Latency columns include common successes only.

| Inputs | Mode | Stock OK | Rust OK | Both | Stock median | Rust median | Stock P95 | Rust P95 | Stock mesh | Rust mesh |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| All 300 | technical | 282 | 258 | 253 | 1.093 | 0.494 | 2.758 | 4.228 | 0.655 | 0.070 |
| All 300 | realistic | 282 | 258 | 253 | 1.202 | 0.644 | 2.820 | 4.475 | 0.665 | 0.072 |
| STEP | technical | 144 | 133 | 130 | 1.230 | 0.659 | 3.643 | 7.367 | 0.781 | 0.237 |
| STEP | realistic | 144 | 133 | 130 | 1.367 | 0.854 | 3.874 | 7.604 | 0.788 | 0.243 |
| STL | technical | 100 | 100 | 100 | 0.536 | 0.411 | 0.665 | 0.492 | 0.131 | 0.002 |
| STL | realistic | 100 | 100 | 100 | 0.677 | 0.544 | 0.911 | 0.726 | 0.132 | 0.002 |
| IGES | technical | 38 | 25 | 23 | 1.115 | 0.526 | 1.685 | 1.771 | 0.705 | 0.108 |
| IGES | realistic | 38 | 25 | 23 | 1.167 | 0.627 | 1.901 | 1.818 | 0.665 | 0.106 |
| STEP ≥5 MB | technical | 14 | 10 | 8 | 5.435 | 6.606 | 28.910 | 45.625 | 4.843 | 6.077 |
| STEP ≥5 MB | realistic | 14 | 10 | 8 | 5.520 | 6.716 | 29.159 | 46.041 | 4.734 | 5.964 |

### Findings

- STL is the strongest candidate for a separate optimization. All 200 STL PNGs matched the reference byte for byte. Realistic median latency fell by about 20%. The median mesh stage was 2.4 ms with the prototype versus 132.1 ms with the stock helper.
- On STEP the realistic median fell, but the P95 nearly doubled. The prototype rejected some inputs with failed bodies or skipped sheets. For the six large assemblies defined in the parent benchmark, stock succeeded on five and Rust on two. On the common 138-solid assembly 108.step, the stock realistic run took 29.16 s compared with 46.04 s for Rust.
- On 23 common IGES successes, 11 triggered a measurement warning. Eight differed on solid count and volume availability. Two exceeded the bounds threshold. On 279.iges the kernels found two and three solids respectively. Volume differed by 24.15%. An independent reference is needed to decide which result is correct.
- Only Rust rendered 105.step, 119.step, 145.step, 267.iges and 280.iges. A separate OCCT import without tessellation agreed on the body counts for all three STEP files. The 802-solid bicycle took 107.93 s in realistic mode. For 267.iges the Rust mesh reached a Y span of 36.89 mm compared with 35.01 mm for the OCCT bounds. Do not treat those five renders as verified replacements.
- Rust was faster on 226 of the 253 common realistic successes. Their cumulative latency was 368.29 s for Rust versus 349.44 s for stock. A few slow models outweighed the median improvement. The largest observed session RSS including failures was 944 MiB for Rust and 596 MiB for stock.
- The prototype used the caller's millimetre assumption on 119.step and 123.step, which express millimetres as a conversion-based unit. This affected unit provenance. The experiment is for preview evaluation only.

## Interpretation

- Coverage counts all 300 pinned inputs. The paired median and nearest-rank P95 compare the same models, successful in both implementations. Failures are retained in the [comparison table](comparison.tsv). A fast rejection does not count towards latency. The [candidate result table](results.tsv) includes per-attempt timings, resident memory estimates and file digests.
- The reference is the archived run on OctoConv `6fa5da5`. The prototype ran later on the same host and pinned files, with the same container limits (Linux arm64, seven CPUs, 8 GiB, two Mesa threads). It ran serially after preflight, one attempt per input and mode. The two sets of timings came from separate runs. The reference had multiple preflight batches. A separate bounds diagnostic ran briefly on the same host during IGES processing. Use the results as an engineering screen, especially for small time differences.
- Both runs use isometric 1280 × 1280 views, steel, a white background, dimensions and the standard mesh preset. Rust uses a chord tolerance of 0.001 times the diagonal of the imported B-rep vertices, falling back to 0.01 mm for an unusable span. OCCT uses its own bounding box and angular tolerance. The resulting triangle counts may differ substantially.
- The comparison normalizes measurements to mm. For the archived run, missing unit labels were recovered with the stock helper's unit readers and the benchmark's mm fallback. IGES files whose original units could not be verified stay unverified. For fresh runs the updated harness captures the unit directly.
- A comparison is flagged when any of the six bounds differs by more than the greater of 0.01 mm and 0.2% of the longest reference dimension, solid counts differ, volume availability differs or positive volumes differ by more than 1%. These thresholds screen for gross differences. They do not certify manufacturing accuracy. `no_volume` means both volumes were null and the other checks passed. Byte identity of two PNGs is a separate observation.

## Reproduce

Use the model image and the source revision of this branch. See the [benchmark instructions](../README.md) to fetch and verify all inputs. The Rust binary is a Linux CLI. Keep the whole trial in an isolated container. Build with Cargo.lock. Keep the helper out of deployed worker images.

```sh
# From the worker repository root on Linux arm64 with Rust installed.
rustup target add aarch64-unknown-linux-musl
export CARGO_TARGET_AARCH64_UNKNOWN_LINUX_MUSL_LINKER=rust-lld
export CARGO_TARGET_DIR="$PWD/benchmarks/cad/rust/target"
cargo build --manifest-path benchmarks/cad/rust/Cargo.toml --release --locked --target aarch64-unknown-linux-musl
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o cadbench ./benchmarks/cad
docker build -t octoconv-cad:probe .
mkdir -p results
```

Give the container's worker user write access to the results directory. Use a new directory for each run. Each invocation writes its own JSONL log. Add `--keep /results/stock-png` or `--keep /results/rust-png` to the corresponding Python invocation to retain images and measurements.

```sh
run_cad_comparison() {
    label=$1
    shift
    docker run --rm --network none --cpus=7 --memory=8g -e LP_NUM_THREADS=2 \
      --tmpfs /tmp:rw,nosuid,nodev,size=1024m -w /tmp \
      -v "$PWD/models:/models:ro" -v "$PWD/results:/results" \
      -v "$PWD/benchmarks/cad:/bench:ro" -v "$PWD/cadbench:/cadbench:ro" \
      "$@" --entrypoint python3 octoconv-cad:probe -B /bench/paired.py /models \
      --tool /cadbench --output "/results/$label.jsonl"
}
run_cad_comparison stock
run_cad_comparison rust -v "$CARGO_TARGET_DIR/aarch64-unknown-linux-musl/release/cad-rust-probe:/usr/local/bin/cad-mesh:ro"
python3 -B benchmarks/cad/rust/compare.py results/stock.jsonl results/rust.jsonl results/comparison.tsv
python3 -B benchmarks/cad/report.py results/rust.jsonl --output results/rust.tsv
```

## Boundaries

The adapter deliberately implements the benchmark subset only. It supports the existing preflight's binary STL output and standard-quality model previews. It does not implement per-face colors, per-body finishes, full unit grammar, IGES sewing parity or CAD repair. It rejects reported partial STEP imports. The Rust kernel computes mass properties on solids, while preview bounds are taken from the tessellation. Surface bodies are not counted as closed solids. STL measurements depend on shared edges, consistent winding and shell orientation. The input guard and output validator remain active for both implementations.

The release build used Rust 1.100.1 with the Linux arm64 musl target and the parallel kernel feature. A subsequent Clippy cleanup switched index iteration to fixed-size chunks. The rebuilt binary reproduced the PNGs and measurements for 001.step, 005.step, 051.stl, 201.stl, 267.iges and 300.iges byte for byte.

The experimental Rust package uses the published kernel unmodified. Check the [upstream license and notices](https://github.com/mmiscool/next.BREP.io_RUST_BREP_KERNEL/blob/master/LICENSE.md) before considering redistribution or changes to the kernel.
