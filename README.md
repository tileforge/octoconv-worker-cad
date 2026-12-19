# octoconv-worker-cad

Cad worker for OctoConv. One process serves one approved manifest over Worker Protocol v2.

The process reads `CAD_STACK` (`model` or `drawing`), `CAD_PROTOCOL_CORE_URL`, `CAD_PROTOCOL_CLIENT_CERT`, `CAD_PROTOCOL_CLIENT_KEY`, `CAD_PROTOCOL_CLIENT_CA`, `CAD_PROTOCOL_WORKER_ID`, and `CAD_PROTOCOL_MANIFEST_PATH`. It does not read `DATABASE_URL` or `REDIS_ADDR`. An empty or unknown `CAD_STACK` stops the process before it dials.

`Dockerfile` is the model image (`CAD_STACK=model`): OCP and VTK, no DXF toolchain. `Dockerfile.drawing` is the drawing image (`CAD_STACK=drawing`): ezdxf and `rsvg-convert`, no OCP and no VTK. Its venv is CPython 3.12, because `numpy==2.5.4` publishes no cp311 wheel. `cad-guard` stays on Debian `python3`. DWG stays out of both images.

`schema/manifest-cad-convert.json` is capability `octoconv.convert.cad`: step to stl, iges to stl. `schema/manifest-cad-render.json` is capability `octoconv.render.cad`: step to png, iges to png, stl to png. `schema/manifest-caddraw-convert.json` is capability `octoconv.convert.caddraw`: dxf to svg, dxf to pdf, dwg to svg, dwg to pdf, dwg to png. `schema/manifest-caddraw-render.json` is capability `octoconv.render.caddraw`: dxf to png, dwg to png. Each capability needs its own worker identity. `legacy.engine` stays `cad` on all four.

## 3D previews

For PNG jobs the Linux worker shares a private, sealed memory buffer between the mesh and render processes. Open CASCADE supplies the triangles for STEP and IGES. For STL previews the sandboxed Rust helper `cad-stl` reads binary or ASCII triangles and measures the mesh without loading Python or Open CASCADE. The worker verifies the count, coordinates and bounds before VTK maps the buffer. Each stage has its own sandbox and timeout. Explicit conversions to STL still write a binary STL file.

An IGES preview with omitted `quality` tries the standard mesh for 20 seconds when at least 35 seconds remain for the mesh stage. On a mesh timeout before measurements are written, the worker starts one draft-quality attempt with a fresh buffer and the remaining budget. An explicit quality setting, an import error or a complexity refusal never triggers this retry. Explicit STL conversion is unchanged. Measurements still come from OCCT geometry and can remain unavailable for invalid solids.

An [optional model image](docs/step-fallback.md) can retry incomplete STEP previews with a sandboxed Rust tessellator. It validates each solid against Open CASCADE and keeps the original CAD measurements. The regular image leaves this fallback disabled.

On Linux the STEP preview helper can triangulate models with at least 512 faces on up to four native Open CASCADE threads. For 16 through 1,024 solids, up to four processes measure the bodies. They pull work from a bounded queue and return results in source order. Free faces, wires or points require a separate calculation of overall bounds.

When both thresholds are met and the native OCCT thread pool is enabled, the first STEP preview attempt splits the CPUs available through Linux process affinity between measurements and triangulation.

| Available logical CPUs | Measurement processes | Mesh threads in the parent |
| --- | ---: | ---: |
| 5 | 3 | 2 |
| 6 | 4 | 2 |
| 7 or more | 4 | 3 |

With fewer than five CPUs the two stages run one after another. During overlap, a separate bounds task for loose geometry goes first if required. Solids with more faces follow before simpler solids. The worker reads results and sums measurements in the original body order. OpenBLAS uses one thread when writing the STEP preview mesh. Only a complete, unflagged mesh within the triangle limit can use the concurrent measurements. The parent reaps all children before any retry. Explicit STL exports keep the serial path.

STL topology and measurements use the original coordinates, including double precision for ASCII input. Only the VTK buffer uses little-endian 32-bit floats. The helper applies the worker's byte and triangle limits before writing that buffer. It checks edge incidence and winding, then computes signed volumes per connected shell. The legacy `cad-mesh stats` command remains available for diagnostics. A failed STL job stops at the Rust helper.

Run `cargo test --locked --manifest-path cmd/cad-stl/Cargo.toml` for the parser and measurement tests. To exercise the shared buffer and failure cases in the model image, mount `cmd/cad-worker/helper` at `/helpers` read-only and run `/opt/venv/bin/python -IB /helpers/cad_memory_test.py`.

For each preview, VTK can use up to four threads to prepare surfaces and Mesa can use up to six to draw the frame. The worker caps each pool by the smaller of the logical CPU count visible at startup and the current Go `GOMAXPROCS` value. OpenBLAS uses one thread for the small projection calculations. On dense meshes the renderer increases the number of spatial buckets used to find identical vertices. It keeps exact point matching and the original face order.

During startup the model worker renders its embedded fixture to compile Mesa shaders for technical, realistic and anodized previews. The v3 model render worker also checks and warms the textured metal shader. It keeps a bounded snapshot in memory after sandbox checks pass. Each render receives a private copy under its own job directory. The worker discards that copy after rendering. An unavailable or incompatible cache layout falls back to cold rendering.

To check the cache in the Linux model image, build the test binary with
`CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -tags cadintegration -o shader.test ./internal/convert`
(adjust GOARCH to the image), mount it read-only and run
`/shader.test -test.run '^TestCADShaderPreflight$' -test.v` as the worker user with Landlock enabled.
This compares cold and warm PNGs in fresh job directories. The one-shot corpus runner skips worker startup and measures cold rendering.

Version 3 of `octoconv.render.cad` accepts a default surface for a STEP, IGES or STL model. The default technical preview uses simple shading for quick inspection. Choose `{"render_mode":"realistic"}` for studio reflections, material texture and soft shadows. The shadow filter uses the key light’s depth map to deepen nearby contacts and keep distant shadow edges soft. A subtle lower reflection helps reveal downward-facing metal surfaces.

Technical previews use 4× multisample antialiasing and omit screen-space ambient occlusion to keep flat faces smooth. The default bare steel retains its warm neutral tint. Other materials, finishes and STEP source colors keep their own shading. Charcoal dimension labels and pale blue guides mark the overall spans where space permits.

For annotated technical previews the worker measures the heading and reserves space for the dimension lines before drawing. VTK fits the chosen view into that area so the worker can place the result at native pixel resolution. The worker validates the full PNG and measures model coverage within the fitted viewport. Realistic previews retain their existing lighting, antialiasing and framing.

Overall dimensions take priority on the PNG. The worker omits secondary labels that would overlap the part, cross other annotations or repeat a visible span along the same axis. The available image size determines how many secondary labels fit. Body measurements in the JSON document remain complete.

With `{"view":"auto"}`, the worker estimates visible area and depth changes across the seven existing views using a bounded surface sample. The result uses the same camera for the part and the dimension lines. The first view defaults to `iso`.

For IGES previews with no view or with `auto`, a frame rejected for insufficient coverage may get one more draw from the sealed mesh. The worker ranks the remaining axial views by projected triangle area and requires a visible surface in the replacement PNG. It keeps the original render deadline and allows at most ten seconds for the extra draw. Explicit views, including `iso`, stay fixed. The original pixel checks still apply.

An explicit mode takes precedence. If you omit it, specifying any material, color, finish or per-body override selects realistic rendering. Both modes support the same views, backgrounds and dimension labels.

| Option | Values | Default |
| --- | --- | --- |
| `render_mode` | `technical`, `realistic` | `technical` unless a surface option is present |
| `material` | `steel`, `aluminum`, `copper` | `steel` |
| `color` | `natural`, `blue`, `black`, `source` (STEP only) | `natural` |
| `finish` | `bare`, `polished`, `anodized`, `matte_powder_coat`, `brushed`, `sandblasted` | `bare` |

Use `{"material":"steel","finish":"brushed"}` for directional strokes along the longest axis of the model bounds. At the ends, the strokes turn along the next longest axis. Choose `sandblasted` for a fine, evenly scattered grain and softer reflections. Both finishes work on the whole model or on individual STEP and IGES solids. Realistic mode filters the grain at the output resolution. Technical mode uses only the finish roughness for shading. The visual grain size is relative to the model and does not specify a manufacturing roughness. Install the matching v3 manifest to enable the new finishes.

For STEP previews, Open CASCADE skips the final pass that marks smooth joins between adjacent faces. VTK shades the triangle mesh directly. The importer keeps geometry repair and solid validation enabled and restores the continuity setting after transfer. Explicit STL export and IGES import keep their usual settings.

For STEP previews, `{"color":"source"}` reads embedded surface colors with XCAF. The sealed mesh carries one sRGB triplet and a presence byte per triangle. VTK uses the specified material and finish for lighting and the natural tint for uncolored faces. Source alpha is ignored. The default `natural` skips XCAF.

The model-wide surface serves as the default. For STEP and IGES, `body_surfaces` overrides it for up to 127 solids. Index the current file's `measurements.bodies` from zero. Specify each index once. Each entry overrides one or more of material, color and finish. The remaining fields inherit the model settings. An out-of-range index fails the job. The sealed style byte uses its low bit for source color presence and its upper seven bits for the override number. VTK groups solids with identical surface options and renders them together with a shared camera and lights.

```json
{"body_surfaces":[{"body":0,"material":"copper","finish":"polished"},{"body":1,"material":"aluminum","color":"blue","finish":"anodized"}]}
```

For example, `{"material":"aluminum","color":"blue","finish":"anodized"}` gives aluminum a blue metallic finish with fine directional grain. Set `finish` to `matte_powder_coat` for a diffuse blue coating. Natural powder coat is neutral gray. An edge-on sheet gets a thin profile when it projects to less than one pixel.

![Technical and realistic views of a flanged bushing in bare steel, polished copper, blue anodized aluminum and blue and black powder coats](docs/preview-surfaces.jpg)

### Optional progressive rendering

For STEP, IGES and STL previews, `{"progressive":true}` requests one technical draft before the final draw in either render mode. The default is false. The worker shares the sealed mesh between both draws and checks the small PNG before sending it to the authenticated attempt preview endpoint. No intermediate file is added to the final outputs. A cache hit, a 256 px target, a short deadline or a failed draft can skip the event.

The draft has no dimensions, is 256–512 px square and uses a separate temporary directory. The draft budget is at most four seconds including a one-second upload limit. The final renderer still uses the original options. The worker can also load the exact preceding v3 manifest during rollout. Only the new manifest advertises progressive mode. Upgrade the core before installing it.

### Repeating a STEP preview

A version 3 CAD assignment can carry `extensions.cad_step_cache_scope` from the core. It partitions the worker's memory by client and session. Older cores, assignments without a valid scope and non-STEP inputs bypass reuse. No public option or manifest change is required.

The model render worker and `cadbench --batch` read these environment variables at startup. Restart the worker to apply changes. An unset or blank value selects the default. Set any limit to zero to disable reuse. Negative, malformed or overflowing values fail startup.

| Variable | Default | Limit per worker |
| --- | --- | --- |
| `CAD_STEP_CACHE_MAX_ENTRIES` | `1` | Number of geometry variants across all clients |
| `CAD_STEP_CACHE_MAX_MIB` | `64` | Total retained mesh and serialized measurement data in whole MiB |
| `CAD_STEP_CACHE_TTL` | `60s` | Lifetime of each entry after insertion, given as a Go duration |

For example, a worker with enough memory for a larger cache can use the following settings.

```dotenv
CAD_STEP_CACHE_MAX_ENTRIES=20
CAD_STEP_CACHE_MAX_MIB=512
CAD_STEP_CACHE_TTL=15m
```

On insertion the worker removes expired entries, then evicts the least recently used entries until both limits are met. A hit updates recency without extending the deadline. A result larger than the entire budget skips storage and leaves the existing entries intact. Allow additional memory for bookkeeping, active jobs and rendering. The worker never caches input files or rendered images. Closing the session or stopping the worker clears the cache.

Every request downloads and checks the assigned file. The key includes its SHA-256 digest, scope, resolved quality, source-color mode, ordered body indices and fallback configuration. A different view, tint, finish or output size can reuse geometry. Each hit receives a fresh mesh buffer and a private measurements draft. The worker seals and validates the mesh, applies unit options, renders with VTK and checks the new PNG. A mesh from the optional Rust fallback retains the Open CASCADE reference and per-body properties. The worker checks each body against that reference on every hit before writing a new draft. A request sent to a different worker imports the model again.

To exercise the cache locally with `cadbench --batch`, supply the same top-level `cache_scope` value of 64 lowercase hexadecimal characters on successive requests in one process. Leave the field out for independent imports. The production worker accepts the scope only through its authenticated protocol assignment.

### Stock measurements

STEP, IGES and STL previews can include two optional fields in the `octoconv.measurements/v1` JSON sidecar.

- `billet_volume` is the product of the three unrounded extents of the model's axis-aligned bounding box, in cubic document units. With `unit: "unspecified"`, it uses cubic model units. An open mesh can still have a measurable billet.
- `material_utilization` is `volume / billet_volume`, a fraction from 0 to 1. For example, a 3 cm³ part in a 9 cm³ billet uses one third of the material. The worker omits this field if the volume is unavailable, only some solids are closed, the mesh has findings or the ratio is invalid. Ratios above 1 by at most `1e-9` round down to 1.

Drawings and models without three positive extents omit both fields. Older sidecars remain valid. Deploy the updated measurements reader before the worker because older strict readers reject unknown fields.

### Model render upgrades

The worker protocol remains version 2. Automatic views, embedded STEP colors and per-solid overrides require model render capability version 3. Deploy the updated core first. Install and approve the exact `schema/manifest-cad-render.json` shipped with the worker image. The binary checks its embedded manifest digest at startup and supplies it to the core in HELLO. Keep the image and manifest together on rollback. Drain pending work, including retries, before changing the approved manifest. A v2 renderer cannot process queued v3 requests.
