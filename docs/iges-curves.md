# Wire-only IGES previews

When the IGES reader reports no load failures, transfers every root and produces edges without faces or isolated vertices, the 3D preview can draw those edges as VTK lines. This path is unavailable for STL export or body overrides. It never fills a contour, extrudes a surface or counts lines as triangles.

Open CASCADE samples each edge according to the requested quality. The private buffer carries one pair of little-endian float32 points per segment. The worker checks the declared count, exact length, finite coordinates and 262,144-segment ceiling before rendering. Both display modes draw the same unlit lines. Omitting the view selects the same isometric projection as `view=iso`. An explicit `view=auto` looks down the shortest axis. Fixed views remain fixed.

Measurements use the input geometry and declare zero solids. Volume and area stay null with reason `no_solids`. Line count appears only in internal diagnostics. Ordinary PNG visibility checks remain in effect, so a sparse drawing can fail at one resolution and pass at another. The pinned 292.iges disc renders at 1280 px, 264.iges passes at 256 px only in the tested sizes, and the incomplete transfer in 257.iges remains ineligible.
