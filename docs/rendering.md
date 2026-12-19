# How the model renderer works

[CAD worker](../README.md) · [Preview options](previews.md) · [Worker setup](worker.md)

## From file to frame

For a 3D preview the Linux worker passes geometry from the mesh process to
VTK through a private, sealed memory buffer. It verifies counts, coordinates
and bounds before VTK maps the buffer. Each stage has its own sandbox and
timeout. Only an explicit STL export writes a binary STL file.

| Input | Geometry and measurements |
|---|---|
| STEP | Open CASCADE imports the model, measures solids and supplies triangles. |
| IGES | Open CASCADE can also process [small faces](iges-faces.md) and [wire-only models](iges-curves.md). |
| STL | The sandboxed Rust helper `cad-stl` reads binary or ASCII triangles and measures the mesh directly. |

For STL, the helper enforces byte and triangle limits. It checks edge
incidence and winding, then computes signed volumes per connected shell.
Topology and measurements use the original coordinates, including double
precision for ASCII input. Only the VTK buffer uses little-endian 32-bit
floats. A failed STL job stops at the Rust helper. The older `cad-mesh stats`
command remains available for diagnostics.

## STEP import

STEP previews skip the final Open CASCADE pass that marks smooth joins
between adjacent faces. VTK shades the triangle mesh directly. Geometry
repair and solid validation stay enabled. The importer restores the continuity
setting after transfer. STL export and IGES import keep their usual settings.

For `{"color":"source"}`, XCAF reads STEP surface colors. Each triangle carries
an sRGB triplet and a style byte. The low bit marks source color presence and
the upper seven identify the per-body override. The default natural color
skips XCAF. VTK groups solids with the same surface settings and draws them
with one camera and shared lights.

The [optional STEP image](step-fallback.md) can retry incomplete previews with
a sandboxed Rust tessellator. It validates each solid against Open CASCADE and
keeps the original measurements. The regular image leaves this fallback off.

### Parallel measurements and meshing

On Linux, STEP models with at least 512 faces can use up to four native
Open CASCADE threads for meshing. For 16 through 1,024 solids, up to four
processes measure bodies from a bounded queue. Free faces, wires or points
need a separate calculation for the overall bounds.

When both thresholds are met and the native thread pool is enabled, the
first preview attempt splits the CPUs available through Linux process
affinity between measurements and triangulation.

| Logical CPUs | Measurement processes | Mesh threads in the parent |
|---|---:|---:|
| 5 | 3 | 2 |
| 6 | 4 | 2 |
| 7 or more | 4 | 3 |

With fewer than five CPUs the stages run in sequence. During overlap the
worker schedules loose geometry bounds first if needed, then solids in order
of decreasing face count. It reads and sums results in source order. OpenBLAS
uses one thread while writing the mesh.

The worker keeps concurrent measurements only for a complete, unflagged mesh
within the triangle limit. The parent reaps all children before retrying.
Explicit STL exports use the serial path.

## IGES retries

- **Mesh timeout.** With `quality` omitted and at least 35 seconds left in
  the mesh stage, the worker gives the standard mesh 20 seconds. If it times
  out before writing measurements, the worker tries draft quality once with
  a fresh buffer and the remaining budget. Explicit quality, import failures
  and complexity refusals skip this retry. Measurements still come from Open
  CASCADE and may be unavailable for invalid solids.
- **Low image coverage.** With `view` omitted or set to `auto`, a rejected
  frame can get one more draw from the sealed mesh. The worker ranks the
  remaining axial views by projected triangle area. The replacement must
  show a visible surface and pass all pixel checks. The extra draw has up
  to ten seconds within the original deadline. Explicit fixed views,
  including `iso`, stay fixed.

## Lighting and framing

Technical previews use 4× multisample antialiasing and omit screen-space
ambient occlusion to keep flat faces smooth. Charcoal labels and pale blue
guides mark the spans. The worker measures the heading and reserves space
for the dimension lines before VTK fits the camera. It places the render at
native pixel resolution, validates the full PNG and checks model coverage
within the fitted viewport.

Realistic mode adds studio reflections, texture and soft shadows. The shadow
filter uses the key light's depth map to deepen nearby contacts and soften
distant shadow edges. A lower reflection reveals downward-facing surfaces.

Per preview, VTK uses up to four threads to prepare surfaces and Mesa uses up
to six to draw. The smaller of the logical CPU count visible at startup and
the current Go `GOMAXPROCS` caps both pools. OpenBLAS uses one thread for
projection calculations. On dense meshes the renderer uses more spatial
buckets to find identical vertices while keeping exact point matching and
the original face order.

## Shader cache

At startup the model worker renders an embedded fixture to compile Mesa
shaders for technical, realistic and anodized previews. The v3 model renderer
also warms and checks the textured metal shader. After sandbox checks pass,
the worker keeps a bounded snapshot in memory. Each render gets a private
copy in its job directory and discards it afterwards. An unavailable or
incompatible cache layout falls back to cold rendering.

The one-shot `cadbench` runner skips worker startup and measures a cold draw.
The [STEP cache](worker.md#repeating-a-step-preview) separately retains
geometry for repeat requests.

## Test the renderer

Build the demo image from the repository root, then run the shared-buffer
and failure tests inside it.

```bash
docker build --target engine -t octoconv-cad-worker:demo .
docker run --rm --network none \
  -v "$PWD/cmd/cad-worker/helper:/helpers:ro" \
  --entrypoint /opt/venv/bin/python octoconv-cad-worker:demo \
  -IB /helpers/cad_memory_test.py
```

To compare cold and warm PNGs in fresh job directories, build the Linux test
binary for the same architecture. Run it as the image's worker user on a
Linux host or VM with Landlock.

```bash
tests="$(mktemp -d)"
arch="$(docker image inspect octoconv-cad-worker:demo --format '{{.Architecture}}')"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -tags cadintegration \
  -o "$tests/shader.test" ./internal/convert
docker run --rm --network none -v "$tests/shader.test:/shader.test:ro" \
  --entrypoint /shader.test octoconv-cad-worker:demo \
  -test.run '^TestCADShaderPreflight$' -test.v
```
