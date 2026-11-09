#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Enroll native Compose contexts; the backend compiles all adapter setup.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
action="${1:-up}"
usage() {
  cat <<'EOF'
Usage: make dev action=up|doctor|config|build|status|logs|down build=true|false
Set RUNTIME_ENV to the protected installation env; it selects RUNTIME_ADAPTER
and RUNTIME_IDENTITY_FILE. Native COMPOSE_FILE / COMPOSE_PROJECT_NAME /
COMPOSE_ENV_FILES select the existing application context. Run from the application
or supply its COMPOSE_FILE. The backend generates private setup and watches updates.
RUNTIME_STATE_DIRECTORY in the env optionally shares one controller across projects.
No owner-authored setup JSON, route table, host registry or flavor flag is accepted.
Requires Python3, Docker CLI/Compose and qualified controller/adapter images.
EOF
}
case "$action" in help|--help|-h) usage; exit 0;; up|doctor|config|build|status|logs|down) ;; *) usage >&2; exit 2;; esac
[[ $# -le 1 ]] || { echo "actions accept no extra arguments; application data is preserved" >&2; exit 2; }
[[ "${DEV_INFRA:-docker}" == docker ]] || { echo "use Kubernetes installation values for other infrastructure" >&2; exit 2; }
runtime_env="${RUNTIME_ENV:-$root/deployments/compose/enforcement-proxy-runtime/integration.env}"
runtime_env="$(python3 -c 'import pathlib,sys;print(pathlib.Path(sys.argv[1]).resolve())' "$runtime_env")"
source "$root/scripts/lib/enforcement-images.sh"
ENFORCEMENT_ENV_FILES=("$runtime_env")
ENFORCEMENT_LOCAL_ENV_FILES=("$runtime_env")
helper="$root/scripts/runtime/adapter_controller.py"
case "$action" in
  up|build|doctor|config)
    [[ -f "$runtime_env" ]] || { echo "missing RUNTIME_ENV: $runtime_env" >&2; exit 2; }
    adapters="$(enforcement_dotenv RUNTIME_ADAPTER "$runtime_env")"
    case "$adapters" in envoy|shadi|openshell) ;; *) echo "set RUNTIME_ADAPTER=envoy, shadi or openshell in RUNTIME_ENV" >&2; exit 2;; esac
    state_root="$(enforcement_dotenv RUNTIME_STATE_DIRECTORY "$runtime_env")"
    ;;
  down|status|logs)
    # Recovery/inspection uses captured scope even when source env disappeared.
    state_root="${RUNTIME_STATE_DIRECTORY:-}"
    if [[ -z "$state_root" ]]; then
      state_root="$(enforcement_dotenv RUNTIME_STATE_DIRECTORY "$runtime_env" 2>/dev/null || true)"
    fi
    ;;
esac
state_root="${state_root:-$(dirname "$runtime_env")/.ioc-runtime}"
state_root="$(python3 -c 'import pathlib,sys;print(pathlib.Path(sys.argv[1]).resolve())' "$state_root")"
timeout="${RUNTIME_WAIT_TIMEOUT:-180}"
[[ "$timeout" =~ ^[1-9][0-9]*$ ]] || { echo "RUNTIME_WAIT_TIMEOUT must be positive seconds" >&2; exit 2; }
prepare_images() {
  local mode="$(enforcement_dotenv RUNTIME_IMAGES "$runtime_env")" ref file key
  # This protected file owns image policy. Derived shell values cannot shadow
  # a later registry/tag/full-reference edit in the backend's fresh snapshots.
  for key in CF_REGISTRY MEDIATION_CORE_IMAGE FRONTEND_IMAGE SIDECAR_IMAGE TRACEPARENT_WASM_IMAGE SHADI_VERIFIER_IMAGE SHADI_HOST_IMAGE SLIM_MCP_HOST_IMAGE OPERATOR_IMAGE OPERATOR_DOCKER_IMAGE MCP_GUARD_IMAGE OPENSHELL_MIDDLEWARE_IMAGE ENFORCEMENT_OPENSHELL_TAG \
      ENFORCEMENT_PROXY_MEDIATION_TAG ENFORCEMENT_PROXY_UI_TAG ENFORCEMENT_SIDECAR_TAG ENFORCEMENT_WASM_TAG ENFORCEMENT_SHADI_TAG ENFORCEMENT_SHADI_HOST_TAG ENFORCEMENT_SLIM_MCP_HOST_TAG ENFORCEMENT_OPERATOR_TAG ENFORCEMENT_MCP_GUARD_TAG \
      DEMO_MEDIATION_IMAGE DEMO_EXPLORER_IMAGE DEMO_SIDECAR_IMAGE DEMO_WASM_IMAGE DEMO_SHADI_VERIFIER_IMAGE DEMO_SHADI_HOST_IMAGE; do unset "$key"; done
  local vendor_refs=("postgres:17-alpine")
  if [[ " $adapters " == *" envoy "* ]]; then vendor_refs+=("envoyproxy/envoy:contrib-v1.38.0"); fi
  ENFORCEMENT_DISABLE_LEGACY_IMAGES=true
  enforcement_resolve_images "${mode:-local}"
  local refs=("$MEDIATION_CORE_IMAGE")
  local files=(Dockerfile.ioc-mediation-core)
  refs+=("$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-scaling-enforcement-proxy-operator-docker)")
  files+=(Dockerfile.ioc-operator)
  if [[ "$adapters" == openshell ]]; then refs+=("$OPENSHELL_MIDDLEWARE_IMAGE"); files+=(Dockerfile.ioc-openshell-middleware); fi
  if [[ " $adapters " == *" envoy "* ]]; then refs+=("$SIDECAR_IMAGE" "$TRACEPARENT_WASM_IMAGE"); files+=(Dockerfile.enforcement-proxy-runtime-sidecar Dockerfile.traceparent-wasm); fi
  if [[ " $adapters " == *" shadi "* ]]; then
    refs+=("$SHADI_VERIFIER_IMAGE" "$SHADI_HOST_IMAGE"); files+=(Dockerfile.ioc-shadi-verifier Dockerfile.ioc-shadi-host)
    if [[ "$(python3 -c 'import json,sys;print(str(json.load(open(sys.argv[1])).get("components",{}).get("native_mcp",False)).lower())' "$context")" == true ]]; then
      refs+=("$SLIM_MCP_HOST_IMAGE"); files+=(Dockerfile.ioc-slim-mcp-host)
    fi
  fi
  case "${DEV_BUILD:-false}" in true|false) ;; *) echo "build must be true or false" >&2; return 2;; esac
  if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then
    for ref in "${refs[@]}"; do docker pull "$ref"; done
  elif [[ "${DEV_BUILD:-false}" == true || "$action" == build ]]; then
    GITHUB_TOKEN="$(enforcement_setting GITHUB_TOKEN)"
    [[ -n "$GITHUB_TOKEN" ]] || { echo "GITHUB_TOKEN required for local private-module builds" >&2; return 2; }
    export GITHUB_TOKEN
    enforcement_require_buildable "${refs[@]}"
    for ((i=0;i<${#refs[@]};i++)); do
      local target=()
      if [[ "${files[$i]}" == Dockerfile.ioc-operator ]]; then target=(--target docker-runtime); fi
      docker build ${target[@]+"${target[@]}"} --secret id=github_token,env=GITHUB_TOKEN -f "$root/deployments/docker/${files[$i]}" -t "${refs[$i]}" "$root"
    done
  else
    for ref in "${refs[@]}"; do docker image inspect "$ref" >/dev/null; done
  fi
  # Startup metadata is qualified before mutation. Acquire vendor components
  # before starting the controller; never pull/build implicitly during apply.
  for ref in "${vendor_refs[@]}"; do
    if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then docker pull "$ref"
    elif ! docker image inspect "$ref" >/dev/null 2>&1; then docker pull "$ref"; fi
  done
}
case "$action" in
  up|build|doctor|config)
    context="$(mktemp "${TMPDIR:-/tmp}/ioc-enrollment.XXXXXX")"
    trap 'rm -f "$context"' EXIT
    python3 "$helper" capture --repo "$root" --environment "$runtime_env" \
      --invocation-directory "$PWD" --state-directory "$state_root" > "$context"
    if [[ "$action" == doctor || "$action" == config ]]; then
      python3 - "$context" <<'PYCHECK'
import json,sys
value=json.load(open(sys.argv[1]))['deployment']
print(json.dumps({'project':value['project'],'installation':value['installation'],'configuration':'native Compose and protected identity/env inputs'}))
PYCHECK
    else
      prepare_images
      unset GITHUB_TOKEN
      if [[ "$action" == up ]]; then
        python3 "$helper" enroll --repo "$root" --context "$context" --timeout "$timeout"
      fi
    fi
    ;;
  down)
    exec python3 "$helper" unenroll --repo "$root" --environment "$runtime_env" \
      --invocation-directory "$PWD" --state-directory "$state_root" --timeout "$timeout"
    ;;
  status)
    exec python3 "$helper" status --repo "$root" --environment "$runtime_env" --state-directory "$state_root"
    ;;
  logs)
    exec python3 "$helper" logs --repo "$root" --environment "$runtime_env" --state-directory "$state_root"
    ;;
esac
