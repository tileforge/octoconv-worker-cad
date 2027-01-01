# 🐙 OctoConv CAD Worker

Render 3D parts with dimensions and download their measurements as JSON.
Export models to STL or GLB and convert drawings to SVG, PDF or PNG.

<p align="center">
  <picture>
    <source media="(max-width: 600px)" srcset="assets/readme/hero-mobile.svg">
    <img src="assets/readme/hero.svg" width="100%"
         alt="The sample STEP block measures 2 × 3 × 1 inches. A render produces a PNG preview and JSON measurements.">
  </picture>
</p>

[Quick start](#quick-start) · [Gallery](#3d-previews) · [Deployment](#standalone-deployment) ·
[Formats](#capabilities-and-formats) · [Worker setup](docs/worker.md) · [Manifests](schema/)

## Quick start

For a local preview you need **Go 1.27.3+** and **Docker** with a Linux host
or VM that supports Landlock. The demo runs the model engine through
[`cadbench`](benchmarks/cad/README.md) without an OctoConv server.

Run this in Bash from the repository root to render the
[sample STEP file](internal/convert/testdata/cad/synthetic/units_inch.step).

```bash
docker build --target engine -t octoconv-cad-worker:demo .
demo="$(mktemp -d)"
arch="$(docker image inspect octoconv-cad-worker:demo --format '{{.Architecture}}')"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$demo/cadbench" ./benchmarks/cad
mkdir "$demo/job"
cp internal/convert/testdata/cad/synthetic/units_inch.step "$demo/job/part.step"

docker run --rm --network none --user "$(id -u):$(id -g)" \
  -v "$demo/cadbench:/cadbench:ro" -v "$demo/job:/job" \
  --entrypoint /cadbench octoconv-cad-worker:demo \
  /job/part.step /job/preview.png '{}'
printf 'Output directory: %s\n' "$demo/job"
cat "$demo/job/preview.png.measurements.json"
```

Open `preview.png` in the printed directory. In `preview.png.measurements.json`,
the bounding box spans **2 × 3 × 1 inches**. The volume rounds to **6 in³**
and the surface area to **22 in²**.

To try a different finish, replace `'{}'` with
`'{"material":"copper","finish":"polished"}'` and rerun the example.
Each run writes to a fresh directory.

## 3D previews

<p align="center">
  <img src="assets/readme/technical.png" width="32%" alt="Technical preview of a bare steel bushing">
  <img src="assets/readme/copper.png" width="32%" alt="Realistic preview of the bushing in polished copper">
  <img src="assets/readme/anodized.png" width="32%" alt="Realistic preview of the bushing in blue anodized aluminum">
</p>

From left to right, the same STL in **bare steel**, **polished copper** and
**blue anodized aluminum**. All three examples hide dimension labels.

The steel preview uses the default technical lighting. The other two use
realistic lighting for reflections, soft shadows and surface texture.
Explore [preview options](docs/previews.md), [compare finishes](docs/previews.md#compare-finishes) or
[style individual solids](docs/previews.md#style-an-assembly).

## Standalone deployment

**Run the worker** on a Linux host or VM with Landlock.
From the root of a fresh [OctoConv Standalone](https://github.com/tileforge/octoconv/blob/main/deploy/standalone/README.md) checkout, run

```sh
./octoconv install --profiles cad
```

**Existing installation.** Changing profiles can restart Core. During a
maintenance window, stop new submissions, [pause active roles](https://github.com/tileforge/octoconv/blob/main/deploy/standalone/README.md#pause-for-maintenance)
and wait for running jobs to finish. Add `cad` to `COMPOSE_PROFILES`
in `deploy/standalone/.env`, keeping the profiles already enabled.
From `deploy/standalone`, run `(unset COMPOSE_PROFILES && docker compose up -d --build)`
so the shell does not override the saved list. Check worker sessions
and resume only the roles you paused.

The `cad` profile starts four workers with separate identities for model
conversion, model previews, drawing conversion and drawing previews.

**Render the sample STEP file through Core.** The result shows the same
2 × 3 × 1 inch block as the local preview.

From the CAD repository root, use Bash, curl and a
[client key](https://github.com/tileforge/octoconv/blob/main/deploy/standalone/README.md#client-access).

```bash
# Use curl 7.76 or later for --fail-with-body.
# Use a trusted host. Before entering a key, check that Core owns the
# loopback port with docker compose ps core in deploy/standalone.
# Set API_PORT to the published port if it differs from 8090.
API="http://127.0.0.1:${API_PORT:-8090}"
read -rs -p 'OctoConv API key ' OCTOCONV_API_KEY
printf 'Authorization: ApiKey %s\n' "$OCTOCONV_API_KEY" |
  curl -q --noproxy 127.0.0.1 -sS --fail-with-body "$API/v1/jobs" -H @- \
  -F operation=render -F target=png \
  -F file=@internal/convert/testdata/cad/synthetic/units_inch.step
```

Enter the `job_id` from the response to [check the job](https://github.com/tileforge/octoconv/blob/main/docs/API.md).

```bash
read -r -p 'Job ID ' JOB_ID
printf 'Authorization: ApiKey %s\n' "$OCTOCONV_API_KEY" |
  curl -q --noproxy 127.0.0.1 -sS --fail-with-body "$API/v1/jobs/$JOB_ID" -H @-
```

Repeat the status request while the job is `queued` or `active`. If it
fails, check `error_code`. When the status is `done`, open `download_url`
for the PNG. In `outputs`, follow the `url` of the `measurements` entry
for the JSON report when available.
Verify signed downloads with the [installation CA](https://github.com/tileforge/octoconv/blob/main/deploy/standalone/README.md#client-access). Send the API key only to Core.

## Setup

Model and drawing jobs use separate images. For a renderer on another host, enable the `cad-render` role and follow
[remote enrollment](https://github.com/tileforge/octoconv/blob/main/deploy/standalone/REMOTE.md). The short role `cad` in `REMOTE_WORKERS`
selects just the 3D renderer. See [worker setup](docs/worker.md) for
manual configuration, the STEP cache and upgrades.

## Capabilities and formats

| Input | Convert | Render |
|---|---|---|
| STEP / STP, IGES / IGS | Binary STL, GLB | PNG + JSON |
| STL | GLB | PNG + JSON |
| DXF | SVG, PDF | PNG |
| DWG | SVG, PDF, PNG | PNG |

With the version 2 CAD conversion manifest, request `convert` with target
`glb` and empty options. The worker reuses the sandboxed preview mesh to
build a self-contained binary glTF model in metres with Y up. STEP and IGES solids
become separate nodes. STL exports as one node even for disconnected shells.
STEP colors are retained when available. Wire-only
IGES uses line primitives. STL coordinates are assumed to be millimetres.
The export is bounded to 64 MiB and 4,096 groups, including loose faces.
Use a PNG render for dimensions and the measurement report.

The OctoConv API returns measurements with the v3 model renderer. Drawing
jobs return the requested file alone. Use `operation=render` for previews
and `operation=convert` for exports.

| Optional operation | Input and output | Standalone profile |
|---|---|---|
| [Create a drawing sheet](#create-a-drawing-sheet) | STEP, IGES or STL → PDF or SVG and JSON | `cad-drawing` |
| [Repair an STL mesh](#repair-an-stl-mesh) | STL → binary STL and JSON | `cad-repair` |
| [Compare drawings](#compare-drawings) | Two PDFs or two DXFs → PNG previews and JSON | `caddraw-diff` |
| [Compare STEP revisions](#compare-step-revisions) | Two STEP files → GLB, PNG and JSON | `cad-diff` |

Add the matching profile alongside `cad` and rebuild the stack. The requests
below reuse `API` and `OCTOCONV_API_KEY` from [Standalone deployment](#standalone-deployment).
Check each returned `job_id` in the same way.

## STEP bill of materials

Open a STEP file with `operation=convert` and `target=glb`. The optional
`asset.extras.bom` contains an XDE occurrence tree and a grouped parts list.
An occurrence can own several GLB bodies. Shared subassemblies count once
per placement, including the parts nested under them. Single-model body
references use the one-based `Body N` names in the GLB.

`operation=compare` includes both lists and quantity, material and mass
changes in the GLB and JSON report. It compares the parts list independently
of the geometric layers. The original part IDs do not address the fused
comparison meshes.

The worker reads STEP product numbers, names and material assignments.
Mass in kg requires an explicit positive density and a validated closed
single solid. Missing data stays null. A nonempty `geometry_key` indicates
approximate matching of anonymous parts by measurements. Check these
matches when handedness or tight tolerances matter.

A bounded reader limits XDE traversal to 512 solids, 1,024 occurrences,
32 levels and 256 KiB of metadata. Older files and outputs near size
limits may omit the inventory.

## Inspect holes and edge chamfers

A STEP to GLB export includes `asset.extras.features`. The worker reads the
analytic surfaces already in memory. A recognized hole has a one-based body
number, diameter, axial depth, start and end coordinates in millimetres, a
unit axis, and a type of `through` or `blind`. The axis of a blind hole runs
toward its bottom. Coordinates use the Z-up CAD frame.

For a compound hole, `depth_mm` measures the pilot cylinder. The optional
`profile` lists sections from the pilot outwards on each side. `total_depth_mm`
includes the counterbore, conical mouth and drill point. Cone angles are
included angles in degrees. A hole chamfer and a fastener countersink can
share identical geometry, so both use `countersink`. Straight rectangular
strips across convex right-angle edges are reported in `chamfers` with
their corners, length, setbacks and acute angle. Only strips at least twice
as long as their sloping width qualify. The profile walk is limited to four
extra sections per end. More deeply nested profiles are omitted.

CAD Diff includes the same data in the JSON report. `before` and `holes`
describe the original and the aligned revision in the same coordinate frame.
`changes` references the two lists by zero-based index. Nearby movements
are estimates. Ambiguous matches appear as unpaired additions and removals.
`profile_changes` lists matched holes with changed end sections. The separate
`chamfer_changes` array indexes `before_chamfers` and `chamfers`. Chamfers
are geometric candidates. Interrupted walls and non-analytic surfaces may
be omitted. This inventory cannot certify manufacturing intent or threads.

Recognition is optional and bounded to 256 holes and 256 edge chamfers per revision. A `limit` or
`unavailable` status means the inventory is unavailable. Older GLBs and
files near the size budget may omit the metadata. The existing PNG rendering
and STEP to STL paths are unchanged.

## Pockets, slots and fillets

The optional STEP feature inventory also describes flat-bottom rectangular
pockets, round-ended slots, open rectangular channels and straight edge
rounds. The reported lengths and widths include rounded ends. Pocket
corner radii belong to the pocket. Fillets require a constant-radius
cylinder tangent to two planes. Interrupted cuts, sloped walls and
variable-radius blends may be omitted.

CAD Diff compares matching features in the aligned frame. Small moves
can be paired by proximity. The lists are geometric estimates and do not
contain CAD history. Up to 128 of these features per revision share the
existing analysis budget. Check `machining_status` before using counts.
Older files can omit these fields.

## Create a drawing sheet

Enable `cad-drawing` to generate a vector PDF or SVG from one STEP, IGES
or STL. The optional worker uses the model image and the same bounded mesh
readers as previews. Each job also returns a JSON report.

```bash
printf 'Authorization: ApiKey %s\n' "$OCTOCONV_API_KEY" |
  curl -q --noproxy 127.0.0.1 -sS --fail-with-body "$API/v1/jobs" -H @- \
  -F operation=drawing -F target=pdf \
  -F file=@bracket.step -F 'opts={"sheet":"a3","projection":"first_angle","hidden_lines":true}'
```

The sheet shows front, right, top and isometric views at a shared scale.
First-angle projection places the right view on the left and the top view
below the front. Set `projection` to `third_angle` to reverse the layout.
`sheet` accepts `a3` (default) or `a4`. Hidden lines are off by default.
Overall dimensions use millimetres. For unscaled STL files, set
`assume_unit` to `mm` (default), `cm`, `m`, `inch`, `foot` or `micrometre`.
Print at 100% to retain the indicated scale.

Use these projections for reference. Curves are approximated by mesh
segments. The sheet does not specify tolerances or feature dimensions.
The worker limits each input to 250,000 triangles or 150,000 wire segments.
A separate budget bounds visibility tests and the final vector paths.

## Repair an STL mesh

Enable the optional `cad-repair` profile and send one ASCII or binary STL.

```bash
printf 'Authorization: ApiKey %s\n' "$OCTOCONV_API_KEY" |
  curl -q --noproxy 127.0.0.1 -sS --fail-with-body "$API/v1/jobs" -H @- \
  -F operation=repair -F target=stl \
  -F file=@part.stl
```

The worker writes a separate binary STL and JSON report. It removes
zero-area triangles and exact duplicates, corrects inconsistent winding
where possible and recomputes normals. A single closed shell is oriented
outward. Multiple shells can represent cavities, so review mixed winding.

By default, openings remain open. Add `-F 'opts={"fill_holes":true}'` to
cap isolated triangular boundaries. This can close intentional openings.
The report lists the counts before and after repair. Inspect
`review_required` and `after.null_reason` before relying on the volume.
The check does not detect self-intersections or certify printability.

Both meshes are limited to 1,000,000 triangles. Coordinates are stored as
float32 in the result. The worker rejects a conversion that would merge
distinct vertices or collapse a face. STL labels and custom attributes
are omitted. The original upload remains subject to Core retention rules.

## Compare drawings

Enable the optional `caddraw-diff` profile from `Dockerfile.drawing`.
Send two PDFs or two DXFs, original first, up to 50 MiB combined.

```bash
printf 'Authorization: ApiKey %s\n' "$OCTOCONV_API_KEY" |
  curl -q --noproxy 127.0.0.1 -sS --fail-with-body "$API/v1/jobs" -H @- \
  -F operation=compare -F target=png \
  -F file=@before.pdf -F file=@after.pdf -F 'opts={"page":1,"revision_page":2}'
```

PDF uses a shared DPI and the upper-left corner of each page.
Page numbers start at 1 and go up to 1000. The revision defaults to the
same page. DXF compares model space in a common frame, with matching units.
Omit page options for DXF.

The primary PNG marks additions in green and removals in red. The preview
places both grayscale revisions side by side. The JSON report records ink
counts, image dimensions and translation in pixels. Set `align` to `true`
to try a translation and tolerate a one-pixel edge difference.
The longest side is at most 1920 pixels. Review small or color-only
changes in the source files.

## Compare STEP revisions

Enable the optional `cad-diff` profile. Send two STEP or STP files in order, original
first. Either file can contain a part or a self-contained assembly of up to 512
valid closed solids. The model uses grey for common material, green for additions
and red for removals.

The comparison uses the union of each revision in its placed coordinates.
Overlaps count once. Splitting a body without changing the occupied space
leaves `changed` false. The report includes input solid counts, bounds, volumes
and the excess volume from overlaps. Loose curves and points are flagged and
excluded. Open surfaces cannot be compared. Automatic alignment moves the
whole revision together.

```bash
printf 'Authorization: ApiKey %s\n' "$OCTOCONV_API_KEY" |
  curl -q --noproxy 127.0.0.1 -sS --fail-with-body "$API/v1/jobs" -H @- \
  -F operation=compare -F target=glb \
  -F file=@original.step -F file=@revision.stp
```

The GLB, PNG and JSON report come from one comparison. The report contains
volumes in mm³, individual changed regions with bounds in mm and the 3×4
transform from revision to original coordinates. `mesh_origin_mm` records
the shared origin used to preserve small details far from zero. Each GLB
node restores that offset in Y-up metres. By default the transform is
the identity. Add `-F 'opts={"align":true}'` to estimate a rigid transform.
Symmetric parts can have multiple plausible orientations. Check the matrix
before relying on alignment for inspection.

## Documentation

| Guide | What you'll find |
|---|---|
| [3D previews](docs/previews.md) | API requests, cameras, surface finishes, draft previews and stock measurements |
| [Run a worker](docs/worker.md) | Docker images, certificates, manifests, upgrades and the STEP cache |
| [Rendering pipeline](docs/rendering.md) | In-memory meshes, IGES retries, thread limits and shader tests |
| [CAD benchmark](benchmarks/cad/README.md) | Inputs, paired results and reproduction steps for 300 models |
| [OctoConv CAD API](https://github.com/tileforge/octoconv/blob/main/docs/CAD.md) | Supported requests, outputs, limits and errors |

## Optional resource metrics

Set `OCTOCONV_WORKER_METRICS=1` inside a dedicated container with a private
cgroup v2 namespace to report CPU usage, memory and process uptime to Core.
100% CPU represents one logical CPU. Set `OCTOCONV_WORKER_VERSION` to an
optional build identifier. Unsupported counters are omitted. By default
the worker sends the original protocol v2 heartbeat.

## Contributing

From the repository root with [mise](https://mise.jdx.dev/), run

```sh
mise install
mise run build
mise run lint
mise run test
```

The Go worker goes into `bin/`. The STL and DWG helpers use their
locked Cargo dependencies and write to each crate's `target/debug/`.
The experimental STEP helper keeps its [separate instructions](docs/step-fallback.md).

For direct Go and Rust checks, run the following commands.

```bash
go build ./...
go vet ./...
go test ./...
cargo test --locked --manifest-path cmd/cad-stl/Cargo.toml
```

When contributing a rendering change, include the input or a reproducible
fixture, the render options and before-and-after previews. See the
[renderer checks](docs/rendering.md#test-the-renderer) for Linux integration tests.

## License

This repository does not specify a project license.
