#!/usr/bin/env sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Generate proxy-owned audit stubs from the repository root.
set -eu
docker build -f scripts/proto/docker/Dockerfile.buf -t ioc-enforcement-proxy-buf:dev .
# Generate from the committed backend/api/spec/buf.lock. Do not run `buf dep update` here: it re-resolves
# googleapis to the newest version in the BSR on every run, so the generated-stubs check in CI failed whenever
# googleapis published. Update the lock on purpose, with `buf dep update` in backend/api/spec, and commit it.
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e XDG_CACHE_HOME=/tmp/.cache -v "$(pwd):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev generate
