#!/bin/sh
# Run at the root of the worker checkout with a read-only input corpus.
set -eu
models=${1:?supply an absolute path to the CAD corpus}
case "$models" in /*) ;; *) echo "use an absolute path" >&2; exit 1 ;; esac
dir=benchmarks/cad/step-transfer/in-memory
image=octoconv-cad-worker:in-memory
docker build --target engine -t "$image-model" . >&2
docker build --target build -t "$image-grid" --build-arg MODEL_IMAGE="$image-model" \
  -f benchmarks/cad/step-transfer/Dockerfile benchmarks/cad >&2
for stage in control candidate; do
  docker build --target "$stage" -t "$image-$stage" --build-arg MODEL_IMAGE="$image-model" \
    --build-arg GRID_BUILD="$image-grid" -f "$dir/Dockerfile" . >&2
done

run_pass() {
  docker run --pull never --rm --network none --read-only --cpus=7 --memory=8g \
    --tmpfs /tmp:rw,noexec,nosuid,nodev,size=1024m -e HOME=/tmp \
    -v "$models:/models:ro" "$image-$1" "$2" "$3"
}

for pass in 1 2 3; do
  if [ "$pass" = 2 ]; then
    run_pass candidate parallel "$pass"
    run_pass control stock "$pass"
  else
    run_pass control stock "$pass"
    run_pass candidate parallel "$pass"
  fi
done
