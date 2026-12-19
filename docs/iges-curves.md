# Wire-only IGES previews

When the IGES reader reports no load failures, transfers every root and produces edges without faces or isolated vertices, the 3D preview can draw those edges as VTK lines. This path is unavailable for STL export or body overrides. It never fills a contour, extrudes a surface or counts lines as triangles.

Open CASCADE samples each edge according to the requested quality. The private buffer carries one pair of little-endian float32 points per segment. The worker checks the declared count, exact length, finite coordinates and 262,144-segment ceiling before rendering. Both display modes draw the same unlit lines. Omitting the view selects the same isometric projection as `view=iso`. An explicit `view=auto` looks down the shortest axis. Fixed views remain fixed.

Measurements use the input geometry and declare zero solids. Volume and area stay null with reason `no_solids`. Line count appears only in internal diagnostics. For lines and B-splines, the worker checks the line directions, origins and every control point before removing bounding-box padding along a constant axis. This keeps a flat drawing from acquiring thickness and a billet volume.

A sparse wire frame can fail the ordinary surface coverage check even when its entire outline is visible. Before annotation, the worker can verify one closed contour against the VTK camera projection. Consecutive endpoints must agree in 3D within one millionth of the longest span. Every projected segment must have visible ink at pixel intervals and all foreground pixels must lie within the stroke footprint. The projected contour must enclose at least 2% of the frame. The usual image size, span, margin and background requirements still apply.

The extra check is bounded to 8,192 segments and a total sampling length of 16 frame widths. It only applies to the validated line buffer. A surface, an incomplete import or an empty frame cannot use this path. The pinned 264.iges contour and 292.iges disc both render at 1280 px. The incomplete transfer in 257.iges remains ineligible.
