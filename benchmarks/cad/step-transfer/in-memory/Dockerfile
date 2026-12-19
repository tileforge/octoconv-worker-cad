ARG MODEL_IMAGE=octoconv-cad-worker:model
ARG GRID_BUILD=octoconv-cad-worker:grid-build
FROM ${GRID_BUILD} AS library
COPY benchmarks/cad/step-transfer/in-memory/session.cxx ./
RUN g++ -std=c++17 -O3 -DNDEBUG -I/inc -I. -fPIC -shared -pthread \
      session.cxx Extrema_GenExtPS.cxx -L/libs -Wl,-z,defs -Wl,-rpath-link=/libs \
      -Wl,--disable-new-dtags,-rpath,/opt/venv/lib/python3.11/site-packages/cadquery_ocp_novtk.libs \
      -lTKGeomBase -lTKG3d -lTKG2d -lTKMath -lTKernel -o step_grid.so

FROM golang:1.27.3-bookworm AS bench
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/cadbench ./benchmarks/cad

FROM ${MODEL_IMAGE} AS control
COPY --from=bench /out/cadbench /usr/local/bin/
COPY benchmarks/cad/step-transfer/in-memory/run.py benchmarks/cad/step-first-preview.tsv /opt/experiment/
ENTRYPOINT ["/usr/bin/python3", "-IB", "/opt/experiment/run.py"]
USER nobody

FROM control AS candidate
COPY --from=library /build/step_grid.so /opt/venv/lib/
COPY --from=control /usr/local/bin/cad-mesh /opt/venv/lib/python3.11/site-packages/stock_mesh.py
COPY --chmod=0755 benchmarks/cad/step-transfer/in-memory/mesh.py /usr/local/bin/cad-mesh
