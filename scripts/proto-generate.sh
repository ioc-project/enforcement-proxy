#!/usr/bin/env sh
set -eu
docker build -f scripts/proto/docker/Dockerfile.buf -t ioc-enforcement-proxy-buf:dev .
docker run --rm -v "$(pwd):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev dep update
docker run --rm -v "$(pwd):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev generate
