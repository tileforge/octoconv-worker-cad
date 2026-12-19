# Build with benchmarks/cad as context. The model image stays unchanged.
ARG MODEL_IMAGE=octoconv-cad-worker:model
FROM ${MODEL_IMAGE} AS model
FROM rust:1.100.0-bookworm AS build
WORKDIR /build
COPY --from=model /opt/venv/lib/python3.11/site-packages/cadquery_ocp_novtk.libs/ /libs/
ADD --checksum=sha256:0d6913eae4bcc09a3653ceced6dda1aec11c35a1513d4c06762c9b002092c68a https://codeload.github.com/Open-Cascade-SAS/OCCT/tar.gz/refs/tags/V8_0_1 /build/occt.tar.gz
# Collect the public headers, then compile just the translation unit under test.
RUN mkdir /inc && tar xzf occt.tar.gz --strip-components=1 --wildcards \
      '*/src/*.hxx' '*/src/*.h' '*/src/*.lxx' '*/src/*.pxx' \
      '*/src/*/Extrema_GenExtPS.cxx' '*/adm/templates/Standard_Version.hxx.in' \
 && find /build/src -type f -exec ln -sf -t /inc {} + \
 && sed 's/@OCC_VERSION_MAJOR@/8/g;s/@OCC_VERSION_MINOR@/0/g;s/@OCC_VERSION_MAINTENANCE@/1/g' \
      adm/templates/Standard_Version.hxx.in > /inc/Standard_Version.hxx \
 && for f in /libs/libTK*.so.8.0.1; do ln -s "$f" "${f%%-*}.so"; done
COPY step-transfer/transfer.cxx step-transfer/grid.hxx step-transfer/grid.patch ./
RUN cp /inc/Extrema_GenExtPS.cxx . && patch -p0 --fuzz=0 < grid.patch \
 && set -- -std=c++17 -O3 -DNDEBUG -I/inc -I. -L/libs -Wl,-rpath-link=/libs \
      -lTKDESTEP -lTKXSBase -lTKBRep -lTKTopAlgo -lTKGeomBase -lTKG3d -lTKG2d -lTKMath -lTKernel -pthread \
 && g++ transfer.cxx "$@" -o stock \
 && g++ transfer.cxx Extrema_GenExtPS.cxx "$@" -Wl,--export-dynamic -o grid

FROM model
WORKDIR /opt/transfer
COPY --from=build /build/stock /build/grid /build/occt.tar.gz ./
COPY step-transfer/transfer.cxx step-transfer/grid.hxx step-transfer/grid.patch step-transfer/Dockerfile ./
COPY models.tsv step-transfer/run.py ./
ENV LD_LIBRARY_PATH=/opt/venv/lib/python3.11/site-packages/cadquery_ocp_novtk.libs
USER nobody
ENTRYPOINT ["/usr/bin/python3", "-IB", "/opt/transfer/run.py"]
