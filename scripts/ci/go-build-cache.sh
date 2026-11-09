#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Transfer the Go compiler cache between the runner filesystem and BuildKit.
set -euo pipefail

if [[ $# -ne 2 || ( "$1" != restore && "$1" != save ) ]]; then
  echo "Usage: $0 restore|save CACHE_DIRECTORY" >&2
  exit 2
fi

operation="$1"
cache_dir="$2"
# A changing build argument reruns transfers without resetting the cache mount.
transfer_id="$(date +%s)-${RANDOM}-${RANDOM}"

if [[ "$operation" == restore ]]; then
  # A cold actions/cache restore has no directory to import.
  if [[ ! -d "$cache_dir" ]]; then
    exit 0
  fi
  docker buildx build --build-arg "CACHE_TRANSFER_ID=$transfer_id" --output type=cacheonly --file - "$cache_dir" <<'DOCKERFILE'
# syntax=docker/dockerfile:1.7
FROM busybox:1.37.0
COPY . /cache-input
ARG CACHE_TRANSFER_ID
RUN --mount=type=cache,target=/root/.cache/go-build \
    test -n "$CACHE_TRANSFER_ID" && cp -a /cache-input/. /root/.cache/go-build/
DOCKERFILE
else
  mkdir -p "$cache_dir"
  scratch_dir="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/ioc-go-cache.XXXXXX")"
  trap 'rm -rf "$scratch_dir"' EXIT
  docker buildx build --build-arg "CACHE_TRANSFER_ID=$transfer_id" --output "type=local,dest=$cache_dir" --file - "$scratch_dir" <<'DOCKERFILE'
# syntax=docker/dockerfile:1.7
FROM busybox:1.37.0 AS cache-export
ARG CACHE_TRANSFER_ID
RUN --mount=type=cache,target=/root/.cache/go-build \
    test -n "$CACHE_TRANSFER_ID" && mkdir /cache-output && cp -a /root/.cache/go-build/. /cache-output/
FROM scratch
COPY --from=cache-export /cache-output/ /
DOCKERFILE
fi
