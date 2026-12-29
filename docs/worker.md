# Run a CAD worker

[CAD worker](../README.md) · [3D previews](previews.md) · [Rendering pipeline](rendering.md)

Each process serves one approved capability. It connects to the OctoConv
core over mutual TLS and pulls assignments using
[Worker Protocol v2](https://github.com/tileforge/octoconv/blob/main/docs/WORKER-PROTOCOL.md).
Use a Linux host or VM with Landlock. For a local test without credentials,
follow the [quick start](../README.md#quick-start).

## Choose a capability

Build the image for the files you handle. Both commands run from the repository root.

```bash
docker build -t octoconv-cad-worker:model .
docker build -f Dockerfile.drawing -t octoconv-cad-worker:drawing .
```

| Image | Capability | Version | Manifest |
|---|---|---:|---|
| [Model](../Dockerfile) | `octoconv.render.cad` | 3 | [3D previews](../schema/manifest-cad-render.json) |
| Model | `octoconv.convert.cad` | 2 | [STL and GLB export](../schema/manifest-cad-convert.json) |
| Model | `octoconv.compare.cad` | 1 | [STEP revision comparison](../schema/manifest-cad-diff.json) |
| [Drawing](../Dockerfile.drawing) | `octoconv.render.caddraw` | 1 | [2D previews](../schema/manifest-caddraw-render.json) |
| Drawing | `octoconv.convert.caddraw` | 1 | [Drawing export](../schema/manifest-caddraw-convert.json) |

Register a separate worker identity for each capability and approve its exact
manifest on the core. All five use `cad` as their legacy engine. Model rendering and STEP comparison accept options.
Use an independent worker identity for the optional `cad-diff` profile.

- **Model** uses Open CASCADE via OCP for STEP and IGES, the Rust `cad-stl`
  helper for STL and VTK for previews. An [optional image](step-fallback.md)
  adds a Rust fallback for incomplete STEP meshes.
- **Drawing** uses `cad-dwg` to turn DWG into ASCII DXF, `ezdxf` to draw
  DXF and `rsvg-convert` for PDF and PNG. The drawing environment uses
  CPython 3.12 for the pinned NumPy wheel. The guard uses Debian's `python3`.

## Connect to the core

Set these environment variables inside the container. Mount certificates,
the key and the manifest read-only as regular files readable by the worker
user (`nobody`).

| Variable | Value |
|---|---|
| `CAD_STACK` | `model` or `drawing`, already set by the corresponding image |
| `CAD_PROTOCOL_CORE_URL` | Absolute HTTPS URL of the dedicated worker listener |
| `CAD_PROTOCOL_WORKER_ID` | Registered worker UUID |
| `CAD_PROTOCOL_CLIENT_CERT` | Path to the client certificate in PEM format |
| `CAD_PROTOCOL_CLIENT_KEY` | Path to the matching private key |
| `CAD_PROTOCOL_CLIENT_CA` | Path to the CA bundle used to verify the core |
| `CAD_PROTOCOL_MANIFEST_PATH` | Path to the approved manifest from the table above |

For example, to run the model renderer, export `CAD_PROTOCOL_CORE_URL` and
`CAD_PROTOCOL_WORKER_ID` in your shell. Set `CAD_TLS_DIR` to the absolute
path of a directory containing the three files mounted below.

```bash
docker run --rm \
  -e CAD_PROTOCOL_CORE_URL -e CAD_PROTOCOL_WORKER_ID \
  -v "$CAD_TLS_DIR:/tls:ro" \
  -v "$PWD/schema/manifest-cad-render.json:/manifest.json:ro" \
  -e CAD_PROTOCOL_CLIENT_CERT=/tls/client.crt \
  -e CAD_PROTOCOL_CLIENT_KEY=/tls/client.key \
  -e CAD_PROTOCOL_CLIENT_CA=/tls/ca.crt \
  -e CAD_PROTOCOL_MANIFEST_PATH=/manifest.json \
  octoconv-cad-worker:model
```

`CAD_WORKER_CONCURRENCY` defaults to `1`. The process refuses to start with
an empty or unknown stack, or with a nonempty `DATABASE_URL` or `REDIS_ADDR`.
It checks the sandbox and the selected toolchain before connecting.

## Model render upgrades

1. Upgrade the core and measurements reader first. Older strict readers
   reject the optional stock fields in [measurements](previews.md#stock-measurements).
2. Drain queued work and retries before changing the approved manifest.
   A v2 renderer cannot process queued v3 requests.
3. Install and approve the model render manifest for the new image.
4. Replace the running worker with a new container using that image and
   mount the approved manifest. The worker reads it once at startup.

To roll back, drain work again, restore approval for the previous manifest
and start a replacement container with the previous image and manifest.

Automatic views, embedded STEP colors and per-solid overrides need the v3
model renderer. Check the manifest for the finishes you use. The worker
checks the SHA-256 digest of the exact manifest bytes, including whitespace,
and sends it in `HELLO`. During rollout it also accepts the
[previous v3 digest](../schema/model.go). Only the current manifest advertises
[progressive previews](previews.md#optional-progressive-rendering).

## Repeating a STEP preview

A v3 assignment can carry `extensions.cad_step_cache_scope` from the core.
The core derives this scope from the authenticated client ID and the
worker's protocol session ID. Older cores, invalid or absent scopes and
other input formats bypass reuse. Clients need no new public option.

The model renderer and `cadbench --batch` read these settings at startup.
Restart to apply changes. Blank or unset values use the defaults. Set any
limit to zero to disable reuse. Negative, malformed or overflowing values
fail startup.

| Variable | Default | Limit per worker |
|---|---|---|
| `CAD_STEP_CACHE_MAX_ENTRIES` | `1` | Geometry variants across all clients |
| `CAD_STEP_CACHE_MAX_MIB` | `64` | Meshes and serialized measurements in whole MiB |
| `CAD_STEP_CACHE_TTL` | `60s` | Lifetime from insertion, as a Go duration |

For example, a worker with enough memory can retain up to 20 variants for
15 minutes within a shared 512 MiB budget.

```dotenv
CAD_STEP_CACHE_MAX_ENTRIES=20
CAD_STEP_CACHE_MAX_MIB=512
CAD_STEP_CACHE_TTL=15m
```

On insertion the worker removes expired entries, then evicts the least
recently used entries until both limits fit. A hit updates recency without
extending the deadline. A result larger than the entire budget skips storage
and leaves existing entries intact. Allow extra memory for bookkeeping,
active jobs and rendering. The cache excludes input files and rendered
images. Ending a client connection leaves cached entries in place. The worker
clears the cache when its protocol session with the core ends or the process
stops.

Every request downloads and checks the file. The key includes its SHA-256
digest, scope, resolved quality, source-color mode, ordered body indices and
fallback configuration. A different view, tint, finish or output size can
reuse geometry on the same worker. A different worker imports the file again.

Each hit gets a fresh mesh buffer and a private measurements draft. The worker
seals and validates the mesh, applies unit options, renders with VTK and
checks the PNG. A mesh from the optional Rust fallback retains the Open CASCADE
reference and per-body properties. The worker checks each body against that
reference on every hit before writing a new draft.

### Try two views in one process

Run the [quick start](../README.md#quick-start) first. In the same Bash
session, send one JSON object per line to [`cadbench --batch`](../benchmarks/cad/main.go).
Reuse the same 64 lowercase hexadecimal characters for `cache_scope`.

```bash
batch="$(mktemp -d)"
cp "$demo/job/part.step" "$batch/part.step"
scope=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
docker run --rm -i --network none --user "$(id -u):$(id -g)" \
  -v "$demo/cadbench:/cadbench:ro" -v "$batch:/job" \
  --entrypoint /cadbench octoconv-cad-worker:demo --batch <<EOF
{"input":"/job/part.step","output":"/job/iso.png","options":{},"cache_scope":"$scope"}
{"input":"/job/part.step","output":"/job/top.png","options":{"view":"top"},"cache_scope":"$scope"}
EOF
```

After `{"ready":true}`, the runner prints one timing record per request.
Check both records for an `error` field. Compare `stage_us.mesh` for the
two views and open `iso.png` and `top.png` in `$batch`. Omit `cache_scope`
for independent imports. The service accepts the scope only through
authenticated assignments.

## Automatic previews

With a compatible Core, include a multipart field named `preview` when
submitting a conversion. For example, `{"enabled":true,"sizes":[128,512,1280],"format":"webp"}`
requests three square stills from the original input. The feature is off
by default. The conversion worker uses its local renderer and the same
job directory. No separate render profile is required for these files.
Read `outputs` by role. Missing previews do not replace the primary result.
