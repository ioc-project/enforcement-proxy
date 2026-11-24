#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Shared by the demo, local Compose runtime and Minikube helper. Never source .env files.

_enforcement_dotenv_parser="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/literal_dotenv.py"

enforcement_dotenv() {
  local key="$1"
  shift
  "${PYTHON:-python3}" "$_enforcement_dotenv_parser" --key "$key" "$@"
}

enforcement_setting() {
  local key="$1" value="${!1:-}"
  shift
  if [[ -z "$value" ]]; then
    if [[ "$#" -gt 0 ]]; then value="$(enforcement_dotenv "$key" "$@")" || return
    else value="$(enforcement_dotenv "$key" "${ENFORCEMENT_ENV_FILES[@]}")" || return; fi
  fi
  printf '%s' "$value"
}

enforcement_image() {
  local full_key="$1" tag_key="$2" local_repository="$3" published_repository="$4" legacy_key="${5:-}"
  local ref tag registry
  ref="$(enforcement_setting "$full_key")" || return
  if [[ -z "$ref" && -n "$legacy_key" && "${ENFORCEMENT_DISABLE_LEGACY_IMAGES:-false}" != true ]]; then ref="$(enforcement_setting "$legacy_key")" || return; fi
  if [[ -n "$ref" ]]; then printf '%s' "$ref"; return; fi
  if [[ "$ENFORCEMENT_IMAGE_MODE" == local ]]; then
    tag="$(enforcement_setting "$tag_key" "${ENFORCEMENT_LOCAL_ENV_FILES[@]}")" || return
    printf '%s:%s' "$local_repository" "${tag:-dev}"
  else
    registry="$(enforcement_setting ENFORCEMENT_REGISTRY)" || return
    if [[ -z "$registry" ]]; then registry="$(enforcement_setting CF_REGISTRY)" || return; fi
    registry="${registry:-ghcr.io/ioc-project}"
    tag="$(enforcement_setting "$tag_key")" || return
    printf '%s/%s:%s' "${registry%/}" "$published_repository" "${tag:-latest}"
  fi
}

enforcement_resolve_images() {
  ENFORCEMENT_IMAGE_MODE="${1:-local}"
  case "$ENFORCEMENT_IMAGE_MODE" in local|pull) ;; *) echo "images must be local or pull" >&2; return 2 ;; esac
  SIDECAR_IMAGE="$(enforcement_image SIDECAR_IMAGE ENFORCEMENT_SIDECAR_TAG ioc-enforcement-sidecar ioc-scaling-enforcement-proxy-sidecar DEMO_SIDECAR_IMAGE)" || return
  TRACEPARENT_WASM_IMAGE="$(enforcement_image TRACEPARENT_WASM_IMAGE ENFORCEMENT_WASM_TAG ioc-enforcement-traceparent ioc-scaling-enforcement-proxy-wasm DEMO_WASM_IMAGE)" || return
  SHADI_VERIFIER_IMAGE="$(enforcement_image SHADI_VERIFIER_IMAGE ENFORCEMENT_SHADI_TAG ioc-enforcement-shadi-verifier ioc-scaling-enforcement-proxy-shadi-verifier DEMO_SHADI_VERIFIER_IMAGE)" || return
  SHADI_HOST_IMAGE="$(enforcement_image SHADI_HOST_IMAGE ENFORCEMENT_SHADI_HOST_TAG ioc-enforcement-shadi-host ioc-scaling-enforcement-proxy-shadi-host DEMO_SHADI_HOST_IMAGE)" || return
  OPENSHELL_MIDDLEWARE_IMAGE="$(enforcement_image OPENSHELL_MIDDLEWARE_IMAGE ENFORCEMENT_OPENSHELL_TAG ioc-enforcement-openshell-middleware ioc-scaling-enforcement-proxy-openshell-middleware)" || return
  SLIM_MCP_HOST_IMAGE="$(enforcement_image SLIM_MCP_HOST_IMAGE ENFORCEMENT_SLIM_MCP_HOST_TAG ioc-enforcement-slim-mcp-host ioc-scaling-enforcement-proxy-slim-mcp-host)" || return
  OPERATOR_IMAGE="$(enforcement_image OPERATOR_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator ioc-scaling-enforcement-proxy-operator)" || return
  MCP_GUARD_IMAGE="$(enforcement_image MCP_GUARD_IMAGE ENFORCEMENT_MCP_GUARD_TAG ioc-mcp-ingress-guard ioc-scaling-enforcement-proxy-mcp-ingress-guard)" || return
  NODE_GUARD_IMAGE="$(enforcement_image NODE_GUARD_IMAGE ENFORCEMENT_NODE_GUARD_TAG ioc-node-guard ioc-scaling-enforcement-proxy-node-guard)" || return
  PROTECTED_PROXY_IMAGE="$(enforcement_image PROTECTED_PROXY_IMAGE ENFORCEMENT_PROTECTED_PROXY_TAG ioc-enforcement-protected-proxy ioc-scaling-enforcement-proxy-protected-proxy)" || return
  export NODE_GUARD_IMAGE PROTECTED_PROXY_IMAGE SIDECAR_IMAGE TRACEPARENT_WASM_IMAGE SHADI_VERIFIER_IMAGE SHADI_HOST_IMAGE SLIM_MCP_HOST_IMAGE OPERATOR_IMAGE MCP_GUARD_IMAGE OPENSHELL_MIDDLEWARE_IMAGE
}

enforcement_require_buildable() {
  local ref
  for ref in "$@"; do
    if [[ "$ref" == *@* ]]; then
      echo "cannot build a digest-pinned image: $ref; use images=pull or build=false" >&2
      return 2
    fi
  done
}
