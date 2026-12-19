# In-memory STEP preview experiment

This follows the [native transfer benchmark](../README.md) through the worker's complete conversion path. Both containers run the same Go `cadbench --batch` converter, OCCT wheel, sandbox, VTK renderer and PNG checks. Only the experimental image changes the entry point for `cad-mesh`. The standard worker image and its API stay unchanged.

## How it works

The candidate loads the patched grid translation unit before importing OCP. The experiment relies on Linux ELF symbol resolution and the OCCT 8.0.1 libraries from the model image. On the two heavy fixtures the runner requires a positive parallel grid count, so a silent fallback to the stock implementation fails the test.

Only the STEP preview transfer gets a private OCCT thread pool. The caller uses up to four logical CPUs from its Linux affinity mask. Each evaluation thread has its own surface adaptor. After the transfer, the helper clears the caller's thread-local pointer, joins the pool and releases it even on an exception. It keeps the original shape in the same process for tessellation and measurements. No intermediate B-rep file is created. The regular OCCT mesher still manages its own pool independently.

The profile counters live in the temporary job directory. The experimental executable and its test metadata are confined to these benchmark images. The optional fork check inspects Linux thread counts separately from the timed jobs, without changing the worker's filesystem permissions.

## Reproduce

Use Python 3.11 or later and Docker BuildKit on a Linux host or Linux Docker VM with at least seven CPUs available. Run at the repository root. Set `models` to the absolute path of the six public fixtures prepared with the [download instructions](../README.md#reproduce). Their directory must be readable and traversable by the container user.

```sh
set -eu
dir=benchmarks/cad/step-transfer/in-memory
sh "$dir/compare.sh" "$models" > memory-results.tsv
docker run --rm --network none --read-only --cpus=7 --memory=8g \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=512m \
  -v "$models:/models:ro" -v "$PWD/$dir:/checks:ro" \
  --entrypoint /opt/venv/bin/python octoconv-cad-worker:in-memory-candidate \
  -IB /checks/test_session.py
python3 -B "$dir/test_results.py"
```

The script builds the stock and experimental images and alternates them over three passes. The second pass reverses the model order. A preflighted worker handles one job at a time. Each job gets a fresh directory, the geometry cache is disabled and the file checksum is checked before conversion. The same [pinned inputs and output digests](../../step-first-preview.tsv) apply to both images. The run stops on a failed job, an unexpected input, a changed PNG, measurements JSON, solid count or triangle count. The offline tests validate the checked-in TSV and exercise the rejection paths.

## Measurements

The [36 local measurements](results.tsv) used Linux arm64, a seven-CPU quota and 8 GiB of memory, 1280 px, realistic shading, dimensions enabled, the default quality and view, and no progressive draft. Each row below is the median of three jobs per version. Wall time covers the conversion from input checks through the final PNG and measurement file. It excludes preflight, copying the input, network transfer and the benchmark's checksum checks. The mesh stage includes import, tessellation and measurements.

| Model | Stock mesh (s) | Parallel mesh (s) | Stock total (s) | Parallel total (s) | Change in total |
| --- | ---: | ---: | ---: | ---: | ---: |
| 108.step | 8.374 | 6.921 | 9.969 | 8.509 | -14.6% |
| 111.step | 8.334 | 6.348 | 9.350 | 7.425 | -20.6% |
| 103.step | 4.150 | 4.333 | 5.037 | 5.184 | +2.9% |
| 104.step | 3.835 | 4.049 | 4.734 | 4.964 | +4.9% |
| 115.step | 2.828 | 3.027 | 4.000 | 4.277 | +6.9% |
| 114.step | 1.707 | 1.789 | 2.446 | 2.596 | +6.1% |

Across 108.step and 111.step the sum of medians fell from 19.32 to 15.93 seconds (17.5%). The four control models had no parallel grids. Together they took 17.02 seconds in the candidate and 16.22 seconds in the stock image (5.0% slower). Across all six, the sum fell from 35.54 to 32.96 seconds (7.3%). All 18 pairs matched the pinned PNG and measurement digests.

The process check verified a single live thread after an interrupted transfer and immediately before each of the four measurement forks. Keeping 108.step in memory preserved its reference image and measurements exactly.

This small sample cannot establish performance or exact output parity for other architectures, other OCCT releases, or arbitrary user files. The implementation is for benchmarking only.
