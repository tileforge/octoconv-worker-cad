# Small IGES surfaces

A model-wide deflection can be larger than a small independent surface. On a partial standard IGES preview, the mesh helper can refine up to 16 missing faces if the only failure flag is the generic meshing failure. The reader must have transferred all roots without load failures. This path excludes solids, shells, styled body overrides and explicit conversions.

Each missing face must have finite bounds, pass the OCCT validity check and have positive finite area. Its diagonal cannot exceed 1% of the model diagonal. The helper uses a chord tolerance of 0.01% of the individual face diagonal, checks the float32 mesh area against OCCT within 1%, and checks each bound within the smaller of 0.1 mm and 1% of the face diagonal. The entire result must fit the original triangle limit and contain triangles for every face.

The pinned 255.iges fixture originally produced triangles for 769 of 771 faces. The two surfaces of revolution have diagonals of about 0.019 and 0.636 model units. With local refinement, all 771 faces mesh. There are no solids, so volume and area remain unavailable in the public document. Files 253.iges and 258.iges have invalid missing faces and remain rejected. The two missing planes of 280.iges have no finite boundary.
