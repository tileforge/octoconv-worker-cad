# octoconv-worker-cad

Cad worker for OctoConv. One process serves one approved manifest over Worker Protocol v2.

The process reads `CAD_STACK` (`model` or `drawing`), `CAD_PROTOCOL_CORE_URL`, `CAD_PROTOCOL_CLIENT_CERT`, `CAD_PROTOCOL_CLIENT_KEY`, `CAD_PROTOCOL_CLIENT_CA`, `CAD_PROTOCOL_WORKER_ID`, and `CAD_PROTOCOL_MANIFEST_PATH`. It does not read `DATABASE_URL` or `REDIS_ADDR`. An empty or unknown `CAD_STACK` stops the process before it dials.

`Dockerfile` is the model image (`CAD_STACK=model`): OCP and VTK, no DXF toolchain. `Dockerfile.drawing` is the drawing image (`CAD_STACK=drawing`): ezdxf and `rsvg-convert`, no OCP and no VTK. Its venv is CPython 3.12, because `numpy==2.5.4` publishes no cp311 wheel. `cad-guard` stays on Debian `python3`. DWG stays out of both images.

`schema/manifest-cad-convert.json` is capability `octoconv.convert.cad`: step to stl, iges to stl. `schema/manifest-cad-render.json` is capability `octoconv.render.cad`: step to png, iges to png, stl to png. `schema/manifest-caddraw-convert.json` is capability `octoconv.convert.caddraw`: dxf to svg, dxf to pdf, dwg to svg, dwg to pdf, dwg to png. `schema/manifest-caddraw-render.json` is capability `octoconv.render.caddraw`: dxf to png, dwg to png. Each capability needs its own worker identity. `legacy.engine` stays `cad` on all four.

## 3D previews

For PNG jobs the Linux worker shares a private, sealed memory buffer between the mesh and render processes. Open CASCADE supplies the triangles for STEP and IGES. STL inputs use their existing triangles. The worker verifies the count, coordinates and bounds before VTK maps the buffer. Each stage has its own sandbox and timeout. Explicit conversions to STL still write a binary STL file.

Version 2 of `octoconv.render.cad` accepts a single surface for a STEP, IGES or STL model. The default technical preview uses simple shading for quick inspection. Choose `{"render_mode":"realistic"}` for studio reflections, material texture and soft shadows.

An explicit mode takes precedence. If you omit it, specifying any material, color or finish selects realistic rendering. Both modes support the same views, backgrounds and dimension labels.

| Option | Values | Default |
| --- | --- | --- |
| `render_mode` | `technical`, `realistic` | `technical` unless a surface option is present |
| `material` | `steel`, `aluminum`, `copper` | `steel` |
| `color` | `natural`, `blue`, `black` | `natural` |
| `finish` | `bare`, `polished`, `anodized`, `matte_powder_coat` | `bare` |

For example, `{"material":"aluminum","color":"blue","finish":"anodized"}` gives aluminum a blue metallic finish with fine directional grain. Set `finish` to `matte_powder_coat` for a diffuse blue coating. Natural powder coat is neutral gray. An edge-on sheet gets a thin profile when it projects to less than one pixel.

![Technical and realistic views of a flanged bushing in bare steel, polished copper, blue anodized aluminum and blue and black powder coats](docs/preview-surfaces.jpg)
