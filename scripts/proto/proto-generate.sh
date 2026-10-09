#!/usr/bin/env sh
# Generate proxy-owned audit stubs from the repository root.
set -eu
docker build -f scripts/proto/docker/Dockerfile.buf -t ioc-enforcement-proxy-buf:dev .
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e XDG_CACHE_HOME=/tmp/.cache -v "$(pwd):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev dep update
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e XDG_CACHE_HOME=/tmp/.cache -v "$(pwd):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev generate
