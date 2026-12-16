# octoconv-worker-cad

Cad worker for OctoConv. One process serves one approved manifest over Worker Protocol v2.

The process reads `CAD_STACK` (`model` or `drawing`), `CAD_PROTOCOL_CORE_URL`, `CAD_PROTOCOL_CLIENT_CERT`, `CAD_PROTOCOL_CLIENT_KEY`, `CAD_PROTOCOL_CLIENT_CA`, `CAD_PROTOCOL_WORKER_ID`, and `CAD_PROTOCOL_MANIFEST_PATH`. It does not read `DATABASE_URL` or `REDIS_ADDR`. An empty or unknown `CAD_STACK` stops the process before it dials.

`Dockerfile` is the model image (`CAD_STACK=model`): OCP and VTK, no DXF toolchain. `Dockerfile.drawing` is the drawing image (`CAD_STACK=drawing`): ezdxf and `rsvg-convert`, no OCP and no VTK. Its venv is CPython 3.12, because `numpy==2.5.4` publishes no cp311 wheel. `cad-guard` stays on Debian `python3`. DWG stays out of both images.

`schema/manifest-cad-convert.json` is capability `octoconv.convert.cad`: step to stl, iges to stl. `schema/manifest-cad-render.json` is capability `octoconv.render.cad`: step to png, iges to png, stl to png. `schema/manifest-caddraw-convert.json` is capability `octoconv.convert.caddraw`: dxf to svg, dxf to pdf, dwg to svg, dwg to pdf, dwg to png. `schema/manifest-caddraw-render.json` is capability `octoconv.render.caddraw`: dxf to png, dwg to png. Each capability needs its own worker identity. `legacy.engine` stays `cad` on all four.

## 3D previews

For PNG jobs the Linux worker shares a private, sealed memory buffer between the mesh and render processes. Open CASCADE supplies the triangles for STEP and IGES. STL inputs use their existing triangles. The worker verifies the count, coordinates and bounds before VTK maps the buffer. Each stage has its own sandbox and timeout. Explicit conversions to STL still write a binary STL file.

Version 2 of `octoconv.render.cad` accepts a single surface for a STEP, IGES or STL model. The default technical preview uses simple shading for quick inspection. Choose `{"render_mode":"realistic"}` for studio reflections, material texture and soft shadows.

With `{"view":"auto"}`, the worker estimates visible area and depth changes across the seven existing views using a bounded surface sample. VTK renders the selected view once. The result uses the same camera for the part and the dimension lines. The default remains `iso`.

An explicit mode takes precedence. If you omit it, specifying any material, color, finish or per-body override selects realistic rendering. Both modes support the same views, backgrounds and dimension labels.

| Option | Values | Default |
| --- | --- | --- |
| `render_mode` | `technical`, `realistic` | `technical` unless a surface option is present |
| `material` | `steel`, `aluminum`, `copper` | `steel` |
| `color` | `natural`, `blue`, `black`, `source` (STEP only) | `natural` |
| `finish` | `bare`, `polished`, `anodized`, `matte_powder_coat` | `bare` |

For STEP previews, `{"color":"source"}` reads embedded surface colors with XCAF. The sealed mesh carries one sRGB triplet and a presence byte per triangle. VTK uses the specified material and finish for lighting and the natural tint for uncolored faces. Source alpha is ignored. The default `natural` skips XCAF.

The model-wide surface serves as the default. For STEP and IGES, `body_surfaces` overrides it for up to 127 solids. Index the current file's `measurements.bodies` from zero. Specify each index once. Each entry overrides one or more of material, color and finish. The remaining fields inherit the model settings. An out-of-range index fails the job. The sealed style byte uses its low bit for source color presence and its upper seven bits for the override number. VTK groups solids with identical surface options and renders them together with a shared camera and lights.

```json
{"body_surfaces":[{"body":0,"material":"copper","finish":"polished"},{"body":1,"material":"aluminum","color":"blue","finish":"anodized"}]}
```

For example, `{"material":"aluminum","color":"blue","finish":"anodized"}` gives aluminum a blue metallic finish with fine directional grain. Set `finish` to `matte_powder_coat` for a diffuse blue coating. Natural powder coat is neutral gray. An edge-on sheet gets a thin profile when it projects to less than one pixel.

![Technical and realistic views of a flanged bushing in bare steel, polished copper, blue anodized aluminum and blue and black powder coats](docs/preview-surfaces.jpg)

### Stock measurements

STEP, IGES and STL previews can include two optional fields in the `octoconv.measurements/v1` JSON sidecar.

- `billet_volume` is the product of the three unrounded extents of the model's axis-aligned bounding box, in cubic document units. With `unit: "unspecified"`, it uses cubic model units. An open mesh can still have a measurable billet.
- `material_utilization` is `volume / billet_volume`, a fraction from 0 to 1. For example, a 3 cm³ part in a 9 cm³ billet uses one third of the material. The worker omits this field if the volume is unavailable, only some solids are closed, the mesh has findings or the ratio is invalid. Ratios above 1 by at most `1e-9` round down to 1.

Drawings and models without three positive extents omit both fields. Older sidecars remain valid. Deploy the updated measurements reader before the worker because older strict readers reject unknown fields.
