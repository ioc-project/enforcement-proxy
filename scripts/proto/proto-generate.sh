#!/usr/bin/env sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Generate only the external OpenShell API stubs used by the adapter.
set -eu
docker build -f scripts/proto/docker/Dockerfile.buf -t ioc-enforcement-proxy-buf:dev .
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e XDG_CACHE_HOME=/tmp/.cache -v "$(pwd):/workspace" -w /workspace/backend/third_party/openshell ioc-enforcement-proxy-buf:dev generate
