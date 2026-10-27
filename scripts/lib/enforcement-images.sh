#!/usr/bin/env bash
# Shared by the demo, local Compose runtime and Minikube helper. Never source .env files.

enforcement_dotenv() {
  local key="$1" value="" file line
  shift
  for file in "$@"; do
    [[ -f "$file" ]] || continue
    line="$(awk -F= -v key="$key" '
      { name=$1; gsub(/^[[:space:]]+|[[:space:]]+$/, "", name); sub(/^export[[:space:]]+/, "", name) }
      name == key {
        sub(/^[^=]*=/, ""); sub(/[[:space:]]+#.*$/, "")
        gsub(/^[[:space:]]+|[[:space:]]+$/, ""); value=$0; found=1
      }
      END { if (found) print "=" value }
    ' "$file")"
    if [[ -n "$line" ]]; then value="${line#=}"; fi
  done
  if [[ "$value" == \"*\" || "$value" == \'*\' ]]; then value="${value:1:${#value}-2}"; fi
  printf '%s' "$value"
}

enforcement_setting() {
  local key="$1" value="${!1:-}"
  shift
  if [[ -z "$value" ]]; then
    if [[ "$#" -gt 0 ]]; then value="$(enforcement_dotenv "$key" "$@")"
    else value="$(enforcement_dotenv "$key" "${ENFORCEMENT_ENV_FILES[@]}")"; fi
  fi
  printf '%s' "$value"
}

enforcement_image() {
  local full_key="$1" tag_key="$2" local_repository="$3" published_repository="$4" legacy_key="${5:-}"
  local ref tag registry
  ref="$(enforcement_setting "$full_key")"
  if [[ -z "$ref" && -n "$legacy_key" ]]; then ref="$(enforcement_setting "$legacy_key")"; fi
  if [[ -n "$ref" ]]; then printf '%s' "$ref"; return; fi
  if [[ "$ENFORCEMENT_IMAGE_MODE" == local ]]; then
    tag="$(enforcement_setting "$tag_key" "${ENFORCEMENT_LOCAL_ENV_FILES[@]}")"
    printf '%s:%s' "$local_repository" "${tag:-dev}"
  else
    registry="$(enforcement_setting CF_REGISTRY)"; registry="${registry:-ghcr.io/cisco-eti}"
    tag="$(enforcement_setting "$tag_key")"
    printf '%s/%s:%s' "${registry%/}" "$published_repository" "${tag:-latest}"
  fi
}

enforcement_resolve_images() {
  ENFORCEMENT_IMAGE_MODE="${1:-local}"
  case "$ENFORCEMENT_IMAGE_MODE" in local|pull) ;; *) echo "images must be local or pull" >&2; return 2 ;; esac
  MEDIATION_CORE_IMAGE="$(enforcement_image MEDIATION_CORE_IMAGE ENFORCEMENT_PROXY_MEDIATION_TAG ioc-scaling-enforcement-mediation ioc-scaling-enforcement-mediation DEMO_MEDIATION_IMAGE)"
  FRONTEND_IMAGE="$(enforcement_image FRONTEND_IMAGE ENFORCEMENT_PROXY_UI_TAG ioc-enforcement-proxy-ui ioc-scaling-enforcement-proxy-ui DEMO_EXPLORER_IMAGE)"
  SIDECAR_IMAGE="$(enforcement_image SIDECAR_IMAGE ENFORCEMENT_SIDECAR_TAG ioc-enforcement-sidecar ioc-scaling-enforcement-proxy-sidecar DEMO_SIDECAR_IMAGE)"
  TRACEPARENT_WASM_IMAGE="$(enforcement_image TRACEPARENT_WASM_IMAGE ENFORCEMENT_WASM_TAG ioc-enforcement-traceparent ioc-scaling-enforcement-proxy-wasm DEMO_WASM_IMAGE)"
  SHADI_VERIFIER_IMAGE="$(enforcement_image SHADI_VERIFIER_IMAGE ENFORCEMENT_SHADI_TAG ioc-enforcement-shadi-verifier ioc-scaling-enforcement-proxy-shadi-verifier DEMO_SHADI_VERIFIER_IMAGE)"
  SHADI_HOST_IMAGE="$(enforcement_image SHADI_HOST_IMAGE ENFORCEMENT_SHADI_HOST_TAG ioc-enforcement-shadi-host ioc-scaling-enforcement-proxy-shadi-host DEMO_SHADI_HOST_IMAGE)"
  SLIM_MCP_HOST_IMAGE="$(enforcement_image SLIM_MCP_HOST_IMAGE ENFORCEMENT_SLIM_MCP_HOST_TAG ioc-enforcement-slim-mcp-host ioc-scaling-enforcement-proxy-slim-mcp-host)"
  OPERATOR_IMAGE="$(enforcement_image OPERATOR_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator ioc-scaling-enforcement-proxy-operator)"
  MCP_GUARD_IMAGE="$(enforcement_image MCP_GUARD_IMAGE ENFORCEMENT_MCP_GUARD_TAG ioc-mcp-ingress-guard ioc-scaling-enforcement-proxy-mcp-ingress-guard)"
  export MEDIATION_CORE_IMAGE FRONTEND_IMAGE SIDECAR_IMAGE TRACEPARENT_WASM_IMAGE SHADI_VERIFIER_IMAGE SHADI_HOST_IMAGE SLIM_MCP_HOST_IMAGE OPERATOR_IMAGE MCP_GUARD_IMAGE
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
