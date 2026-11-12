#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Artifacts must come from this workflow run and the exact checkout revision.
set -euo pipefail
: "${CI_IMAGE_SHA:?current commit required}"
: "${OPERATOR_DOCKER_IMAGE:?image required}"
: "${SIDECAR_IMAGE:?image required}"
: "${WASM_IMAGE:?image required}"
: "${SHADI_VERIFIER_IMAGE:?image required}"
: "${SHADI_HOST_IMAGE:?image required}"
: "${SLIM_MCP_HOST_IMAGE:?image required}"
: "${OPENSHELL_MIDDLEWARE_IMAGE:?image required}"
[[ "$CI_IMAGE_SHA" =~ ^[0-9a-f]{40}$ ]] || { echo 'Invalid commit SHA' >&2; exit 2; }
for image in operator sidecar wasm shadi-verifier shadi-host slim-mcp-host openshell-middleware fixtures; do
  gzip -dc "$1/$image.tar.gz" | docker load
done
while read -r source destination; do
  docker image inspect "$source:ci-$CI_IMAGE_SHA" > /dev/null
  docker tag "$source:ci-$CI_IMAGE_SHA" "$destination"
done <<IMAGES
$OPERATOR_DOCKER_IMAGE ioc-operator-docker:integration
$SIDECAR_IMAGE ioc-composed-sidecar:integration
$WASM_IMAGE ioc-composed-wasm:integration
$SHADI_VERIFIER_IMAGE ioc-enforcement-shadi-verifier:dev
$SHADI_HOST_IMAGE ioc-enforcement-shadi-host:dev
$SLIM_MCP_HOST_IMAGE ioc-enforcement-slim-mcp-host:dev
$OPENSHELL_MIDDLEWARE_IMAGE ioc-enforcement-openshell-middleware:integration
ioc-openshell-application ioc-openshell-application:integration
ioc-controller-application ioc-controller-application:integration
ioc-composed-fixture ioc-composed-fixture:integration
IMAGES
