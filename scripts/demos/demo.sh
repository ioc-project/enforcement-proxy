#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Native NOA application lifecycle; all adapter setup belongs to the public runtime.
set -Eeuo pipefail
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
common_dir="$(git -C "$repo_root" rev-parse --path-format=absolute --git-common-dir)"
primary_root="$(dirname "$common_dir")"
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$(dirname "$primary_root")/cognition-fabric}"
usage() {
  cat <<'HELP'
usage: make demo name=noa|example-mas adapter=envoy|openshell infra=docker|mini-kube action=<action>
actions: up, doctor, config, images, build, verify, mcp-verify, status, logs, down
NOA Minikube also supports response-verify for the Envoy JSON response profile.
example-mas: full CFN/OXP developer guide; Envoy or OpenShell on Docker/Minikube, bootstrap=yes|no.
advanced: execution-containers, cf-stop, cf-start, reset, test, register-ce, attach
bootstrap=yes explicitly provisions canonical CFN records once and captures their IDs.
bootstrap=no starts the platform; attach identity=/absolute/identities.yaml adopts an existing MAS.
recover_mas_id=<exact-id> recovers only an owned pending provisioning receipt.
Docker owner policy: demos/docker-compose/noa/.env. Launchers generate one private ioc.yaml v2 per installation.
up/attach persist images=local|pull there. build=false reuses acquired images.
OpenShell: Docker and native Minikube lifecycle; see the selected NOA run guide.
HELP
}
case "${1:-}" in --help|help) usage; exit 0;; esac
python="${PYTHON:-python3}"
export PYTHON="$python"
demo="${1:-}"; action="${2:-up}"; adapter="${3:-}"; infra="${4:-docker}"
if [[ "$demo" == example-mas ]]; then
  example_args=("$action" --infra "$infra")
  [[ -z "$adapter" ]] || example_args+=(--adapter "$adapter")
  if [[ "$infra" == mini-kube ]]; then
    exec "$python" "$repo_root/demos/mini-kube/example-mas/scripts/run.py" "${example_args[@]}"
  fi
  exec "$python" "$repo_root/demos/docker-compose/example-mas/scripts/run.py" "${example_args[@]}"
fi
[[ "$demo" == noa ]] || { usage >&2; exit 2; }
case "$adapter" in ''|envoy|openshell) ;; *) echo 'adapter must be envoy or openshell' >&2; exit 2;; esac
case "$infra" in docker|mini-kube) ;; *) echo 'infra must be docker or mini-kube' >&2; exit 2;; esac
demo_build="${DEMO_BUILD:-true}"; demo_bootstrap="${DEMO_BOOTSTRAP:-yes}"
case "$demo_build" in true|false) ;; *) echo 'build must be true or false' >&2; exit 2;; esac
case "$demo_bootstrap" in yes|no) ;; *) echo 'bootstrap must be yes or no' >&2; exit 2;; esac
if [[ "$infra" == mini-kube ]]; then
  adapter="${adapter:-envoy}"
  [[ "$action" != config ]] || action=template
  export DEMO_BUILD="$demo_build" DEMO_ADAPTER="$adapter" DEMO_BOOTSTRAP="$demo_bootstrap"
  exec bash "$repo_root/scripts/demos/run-noa-mini-kube.sh" "$action"
fi
case "$action" in up|doctor|config|images|build|verify|mcp-verify|status|logs|down|execution-containers|cf-stop|cf-start|reset|test|register-ce|attach) ;; *) usage >&2; exit 2;; esac
case "$action" in
  up|attach|register-ce|status|down|doctor)
    "$python" "$repo_root/scripts/demos/docker_cli.py" check;;
esac
demo_root="$repo_root/demos/docker-compose/noa"
demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"
[[ -f "$demo_env_file" ]] || { echo "Copy $demo_root/.env.example to $demo_env_file" >&2; exit 2; }
cf_compose_dir="$cfn_deployment_root"
[[ ! -f "$cfn_deployment_root/deploy/docker-compose.yml" ]] || cf_compose_dir="$cfn_deployment_root/deploy"
[[ -f "$cf_compose_dir/docker-compose.yml" && -f "$cfn_deployment_root/.env" ]] || { echo "Missing configured CF deployment: $cfn_deployment_root" >&2; exit 2; }
# The operator verifies this exact path against Compose container ownership labels.
cf_compose_dir="$(cd -- "$cf_compose_dir" && pwd -P)"
owner_adapter="$("$python" "$repo_root/scripts/lib/literal_dotenv.py" --key RUNTIME_ADAPTER "$demo_env_file")"
explicit_adapter="$adapter"
adapter="${adapter:-${owner_adapter:-envoy}}"
case "$adapter" in envoy|openshell) ;; *) echo 'owner RUNTIME_ADAPTER must be envoy or openshell' >&2; exit 2;; esac
case "$action" in
  status|logs|verify|mcp-verify|down|execution-containers|register-ce)
    if [[ -n "$explicit_adapter" && -n "$owner_adapter" && "$adapter" != "$owner_adapter" ]]; then
      echo "Requested adapter differs from the protected installation; use adapter=$owner_adapter for $action." >&2
      exit 2
    fi;;
esac
case "$action" in
  doctor|up|attach|register-ce|verify|mcp-verify)
    "$python" -c 'import yaml' >/dev/null 2>&1 || { echo "Install demo Python dependencies: python3 -m pip install -r $demo_root/requirements.txt" >&2; exit 2; };;
esac
# Preview is nonsecret and does not change the protected desired installation.
configuration=(--owner "$demo_env_file" --repo "$repo_root" --cf "$cfn_deployment_root" --adapter "$adapter")
[[ -z "${DEMO_IMAGES:-}" ]] || configuration+=(--images "$DEMO_IMAGES")
[[ -z "${DEMO_IDENTITY_FILE:-}" ]] || configuration+=(--identity "$DEMO_IDENTITY_FILE")
if [[ "$action" == attach && -z "${DEMO_IDENTITY_FILE:-}" ]]; then
  echo 'attach requires identity=/absolute/identities.yaml with all canonical IDs' >&2
  exit 2
fi
configuration_context="$("$python" "$repo_root/scripts/demos/configure_noa.py" "${configuration[@]}" --preview)"
context_key() { printf '%s' "$configuration_context" | "$python" -c 'import json,sys; print(json.load(sys.stdin).get(sys.argv[1], ""))' "$1"; }
identity_file="$(context_key RUNTIME_IDENTITY_FILE)"
canonical_identity_file="$(context_key DEMO_CANONICAL_IDENTITY_FILE)"
identity_directory="$(context_key DEMO_IDENTITY_DIRECTORY)"
external_identity=false
if [[ "$canonical_identity_file" != "$(context_key DEMO_ROOT)/.local/automatic/identities.json" || -n "${DEMO_IDENTITY_FILE:-}" ]]; then external_identity=true; fi
persist_configuration() {
  local validation=()
  [[ "$external_identity" != true ]] || validation=(--require-identity)
  "$python" "$repo_root/scripts/demos/configure_noa.py" "${configuration[@]}" ${validation[@]+"${validation[@]}"}
}
# Reject partial supplied IDs before any image, platform or owner mutation.
if [[ ( "$action" == up || "$action" == attach || "$action" == register-ce ) && "$external_identity" == true ]]; then
  "$python" "$repo_root/scripts/demos/configure_noa.py" "${configuration[@]}" --preview --require-identity >/dev/null
fi
source "$repo_root/scripts/lib/enforcement-images.sh"
ENFORCEMENT_ENV_FILES=("$demo_env_file")
ENFORCEMENT_LOCAL_ENV_FILES=("$demo_env_file")
ENFORCEMENT_DISABLE_LEGACY_IMAGES=true
owner() { enforcement_dotenv "$1" "$demo_env_file"; }
setting() { enforcement_dotenv "$1" "$cfn_deployment_root/.env" "$demo_env_file"; }
demo_images="$(context_key RUNTIME_IMAGES)"
# The same resolver as the public runtime, without shell/CF aliases overriding policy.
while IFS= read -r key; do [[ -z "$key" ]] || unset "$key"; done < <(compgen -v | "$python" -c 'import sys; print("\n".join(k.strip() for k in sys.stdin if k.startswith("ENFORCEMENT_") and k.strip().endswith("_TAG")))')
for key in CF_REGISTRY ENFORCEMENT_REGISTRY SIDECAR_IMAGE TRACEPARENT_WASM_IMAGE OPERATOR_IMAGE OPERATOR_DOCKER_IMAGE MCP_GUARD_IMAGE OPENSHELL_MIDDLEWARE_IMAGE; do unset "$key"; done
enforcement_resolve_images "$demo_images"
OPERATOR_DOCKER_IMAGE="$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-operator-docker)"
export OPERATOR_DOCKER_IMAGE
demo_platform="$(owner DEMO_PLATFORM)"; demo_platform="${demo_platform:-linux/arm64}"
export RUNTIME_ENV="$demo_env_file" DEMO_IDENTITY_DIRECTORY="$identity_directory" RUNTIME_IDENTITY_FILE="$identity_file"
mgmt_url="$(setting DEMO_MGMT_URL)"; mgmt_url="${DEMO_MGMT_URL:-${mgmt_url:-http://localhost:9000}}"
cfn_name="$(setting CFN_NAME)"
cf_project="$(context_key COMPOSE_PROJECT_NAME)"
export COMPOSE_PROJECT_NAME="$cf_project"
native_files=()
while IFS= read -r file; do native_files+=(-f "$file"); done < <(context_key COMPOSE_FILE | "$python" -c 'import os,sys; print("\n".join(sys.stdin.read().strip().split(os.pathsep)))')
compose() {
  "$python" "$repo_root/scripts/demos/configure_noa.py" "${configuration[@]}" --exec docker compose --project-directory "$cf_compose_dir" --project-name "$cf_project" \
    --profile demo-ce --profile ui --profile "$adapter" \
    --env-file "$cfn_deployment_root/.env" --env-file "$demo_env_file" \
    "${native_files[@]}" \
    -f "$repo_root/deployments/compose/enforcement-proxy-runtime/compose.yaml" "$@"
}
qualify_audits() {
  local cfn_binding
  cfn_binding="$(compose port ioc-scale-cfn-svc 9002)"
  cfn_binding="${cfn_binding%%$'\n'*}"
  cfn_binding="${cfn_binding/0.0.0.0/127.0.0.1}"
  [[ -n "$cfn_binding" ]] || { echo 'CFN audit HTTP port is not published' >&2; return 2; }
  "$python" "$repo_root/scripts/demos/check_cf_contract.py" --audit-since "$1" --cfn-url "http://$cfn_binding"
}
runtime() {
  "$python" "$repo_root/scripts/demos/docker_cli.py" "$2" --owner "$demo_env_file"
}
openshell() {
  DEMO_ENV_FILE="$demo_env_file" DEMO_CFN_DEPLOYMENT_ROOT="$cfn_deployment_root" "$python" "$repo_root/scripts/demos/noa_openshell.py" "$1"
}
preflight() {
  command -v docker >/dev/null
  docker info >/dev/null
  compose config --quiet
  compose --profile '*' config --format json | "$python" "$repo_root/scripts/demos/check_cf_contract.py" "$demo_root/cf-contract.json"
}
noa_cli() {
  "$python" "$repo_root/scripts/demos/noa_cli.py" "$1" --owner "$demo_env_file" \
    --management-url "$mgmt_url" --cfn-name "$cfn_name" "${@:2}"
}
bind_workspace() {
  noa_cli bind-workspace
}
up_platform() { noa_cli platform-up; bind_workspace; }
reload_cfn() { noa_cli platform-restart; }
prepare_helpers() {
  local mas="$(setting DEMO_MAS_IMAGE)"
  mas="${mas:-ghcr.io/ioc-project/noa-trip-planner-a2a:latest}"
  if [[ "$adapter" != openshell ]]; then
    if [[ "$demo_images" == pull ]]; then
      docker pull "$MCP_GUARD_IMAGE"
    elif [[ "$demo_build" == true || "$action" == build ]]; then
      enforcement_require_buildable "$MCP_GUARD_IMAGE"
      docker build --platform "$demo_platform" -t "$MCP_GUARD_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.mcp-ingress-guard" "$repo_root"
    else
      docker image inspect "$MCP_GUARD_IMAGE" >/dev/null
    fi
  fi
  if [[ "$demo_build" == true || "$action" == build ]]; then
    docker build --pull --platform "$demo_platform" --target "$adapter" --build-arg "MAS_IMAGE=$mas" -t "ioc-noa-mas-$adapter:dev" "$repo_root/demos/applications/noa"
    docker build --platform "$demo_platform" -t ioc-noa-demo-ui:dev "$demo_root/ui"
  else
    docker image inspect "ioc-noa-mas-$adapter:dev" >/dev/null
    docker image inspect ioc-noa-demo-ui:dev >/dev/null
  fi
}
build_runtime_images() {
  local refs=() files=() ref i
  refs+=("$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-operator-docker)")
  files+=(Dockerfile.ioc-operator)
  if [[ "$adapter" == envoy ]]; then
    refs+=("$SIDECAR_IMAGE" "$TRACEPARENT_WASM_IMAGE")
    files+=(Dockerfile.enforcement-proxy-runtime-sidecar Dockerfile.traceparent-wasm)
  else
    refs+=("$OPENSHELL_MIDDLEWARE_IMAGE")
    files+=(Dockerfile.ioc-openshell-middleware)
  fi
  if [[ "$demo_images" == pull ]]; then
    for ref in "${refs[@]}"; do docker pull "$ref"; done
    return
  fi
  enforcement_require_buildable "${refs[@]}"
  for ((i=0; i<${#refs[@]}; i++)); do
    local target=()
    [[ "${files[$i]}" != Dockerfile.ioc-operator ]] || target=(--target docker-runtime)
    docker build ${target[@]+"${target[@]}"} -t "${refs[$i]}" \
      -f "$repo_root/deployments/docker/${files[$i]}" "$repo_root"
  done
  unset GITHUB_TOKEN
}
validate_identity() {
  "$python" - "$demo_root/verification" "$adapter" "$canonical_identity_file" "$cf_project" "$(context_key RUNTIME_IDENTITY_RECEIPT)" <<'PY'
import sys
sys.path.insert(0, sys.argv[1])
from deployment_identity import load_deployment_identity
if sys.argv[2] == 'openshell':
    from openshell_identity import OpenShellIdentity
    OpenShellIdentity(sys.argv[3], sys.argv[4], receipt=sys.argv[5] or None)
else:
    load_deployment_identity(sys.argv[2], sys.argv[3], project=sys.argv[4])
PY
}
start_workload() {
  validate_identity
  persist_configuration
  noa_cli ce-up
  noa_cli associate-ce
  reload_cfn
  # Public enrollment builds/acquires the controller and selected adapters,
  # then waits for Active. It creates routes/hosts/credentials and steers apps.
  if [[ "$adapter" == openshell ]]; then
    local needs_bootstrap
    needs_bootstrap="$(openshell bootstrap-needed)"
    if [[ "$needs_bootstrap" == true ]]; then
      compose -f "$(context_key NOA_OPENSHELL_STATE_DIRECTORY)/bootstrap.compose.json" up -d --no-build --wait openshell-middleware
    elif [[ "$needs_bootstrap" != false ]]; then
      echo 'Invalid OpenShell bootstrap observation' >&2; return 2
    fi
    openshell gateway-up
    runtime false up
  else
    runtime "$demo_build" up
    local native_state="$(owner NOA_OPENSHELL_STATE_DIRECTORY)"
    if [[ "$owner_adapter" == openshell || -f "${native_state:-$demo_root/.local/openshell}/gateway.compose.json" ]]; then
      openshell gateway-down
    fi
  fi
  # The controller already qualified all governed dependencies. Letting this
  # source-only Compose call recreate them would remove generated steering.
  # Envoy owns the enrolled UI attachment as an explicit ingress capability.
  # Reapplying the source-only model would detach it from the private network.
  if [[ "$adapter" != envoy ]]; then
    compose up -d --no-deps --no-build --wait demo-noa-ui
  fi
  local ui_port="$(setting NOA_UI_PORT)"
  echo "NOA ready ($adapter). UI http://localhost:${ui_port:-18090} | CFN UI http://localhost:9001"
}
stop_workload() {
  runtime false down
  local existing service
  existing="$(compose ps --all --services)"
  for service in demo-noa-ui noa noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp mcp-ingress-guard mcp-network; do
    if printf '%s\n' "$existing" | grep -Fxq "$service"; then compose rm --stop --force "$service"; fi
  done
  local native_state="$(owner NOA_OPENSHELL_STATE_DIRECTORY)"
  if [[ "$adapter" == openshell || -f "${native_state:-$demo_root/.local/openshell}/gateway.compose.json" ]]; then
    openshell gateway-down
  fi
}
case "$action" in
  up|attach|register-ce|down|build|cf-stop|cf-start)
    if [[ "${IOC_DEMO_LOCK_PARENT:-}" != "$PPID" ]]; then
      exec "$python" "$repo_root/scripts/demos/docker_cli.py" dispatch \
        --directory "$(dirname "$(context_key RUNTIME_STATE_DIRECTORY)")" \
        --command bash "$repo_root/scripts/demos/demo.sh" "$@"
    fi;;
esac
case "$action" in
  config) compose config --quiet; compose config --services;;
  images) compose config --images | sort -u;;
  doctor) preflight; echo 'Native configuration and CF contract validated; live enforcement still requires up and verify.';;
  status) compose ps --all; runtime false status;;
  logs) compose logs --follow --tail 100;;
  build) preflight; prepare_helpers; build_runtime_images;;
  up)
    trap 'echo "NOA startup failed; application data and volumes retained." >&2' ERR
    preflight; prepare_helpers
    # Source builds remain demo-owned; installed packages contain no build contexts.
    if [[ "$adapter" != openshell && "$demo_build" == true ]]; then build_runtime_images; fi
    if [[ "$adapter" == openshell ]]; then
      if [[ "$demo_build" == true || "$demo_images" == pull ]]; then build_runtime_images
      else
        for ref in "$OPERATOR_DOCKER_IMAGE" "$OPENSHELL_MIDDLEWARE_IMAGE"; do docker image inspect "$ref" >/dev/null; done
      fi
    fi
    persist_configuration
    [[ "$adapter" != openshell ]] || openshell prepare
    up_platform
    if [[ "$demo_bootstrap" == no ]]; then
      echo 'Platform ready. Supply complete canonical identities with action=attach identity=/absolute/identities.yaml; register and associate the CE explicitly.'
    else
      if [[ "$external_identity" == true ]]; then
        "$python" "$repo_root/scripts/demos/attach_noa.py" --adapter "$adapter" --identity "$canonical_identity_file" --project "$cf_project" --output "$identity_directory"
      else
        recover=(); [[ -z "${DEMO_RECOVER_MAS_ID:-}" ]] || recover=(--recover-mas-id "$DEMO_RECOVER_MAS_ID")
        noa_cli register ${recover[@]+"${recover[@]}"}
        persist_configuration
      fi
      start_workload
    fi;;
  attach)
    [[ -n "${DEMO_IDENTITY_FILE:-}" ]] || { echo 'attach requires identity=/absolute/identities.yaml with all canonical IDs' >&2; exit 2; }
    preflight
    validate_identity
    if [[ "$demo_build" == true ]]; then build_runtime_images; fi
    [[ "$adapter" != openshell ]] || openshell prepare
    "$python" "$repo_root/scripts/demos/attach_noa.py" --adapter "$adapter" --identity "$canonical_identity_file" --project "$cf_project" --output "$identity_directory"
    persist_configuration
    start_workload;;
  register-ce)
    if [[ "$external_identity" == true ]]; then
      validate_identity
      "$python" "$repo_root/scripts/demos/attach_noa.py" --adapter "$adapter" --identity "$canonical_identity_file" --project "$cf_project" --output "$identity_directory"
    fi
    [[ -f "$identity_directory/mas-id" && -f "$identity_directory/ce-config.json" ]] || { echo 'Prepare the complete identity artifact with attach first.' >&2; exit 2; }
    persist_configuration
    noa_cli ce-up; noa_cli associate-ce;;
  down) stop_workload;;
  cf-stop) compose stop ioc-scale-cfn-svc;;
  cf-start) compose up -d --wait --no-deps ioc-scale-cfn-svc;;
  reset) echo 'Audit records are owned by CFN; use its administrative lifecycle.';;
  execution-containers)
    services=(noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp)
    compose ps -q "${services[@]}";;
  verify)
    audit_since="$("$python" -c 'from datetime import datetime,timezone; print(datetime.now(timezone.utc).isoformat())')"
    qualification_status=0
    if [[ "$adapter" == openshell ]]; then checks=(verify_openshell.py)
    else
      checks=(verify.py enforcement.py sdk_events.py)
      case "$(setting A2A_RESPONSE_ENABLED)" in 1|t|T|true|True|TRUE) checks+=(responses.py);; esac
    fi
    for check in "${checks[@]}"; do NOA_ADAPTER="$adapter" "$python" "$demo_root/verification/$check" || qualification_status=$?; done
    if [[ "$qualification_status" == 0 ]]; then
      qualify_audits "$audit_since" || qualification_status=$?
    fi
    exit "$qualification_status";;
  mcp-verify)
    echo 'Docker MCP qualification is included in action=verify' >&2; exit 2;;
  test)
    mas="$(setting DEMO_MAS_IMAGE)"; mas="${mas:-ghcr.io/ioc-project/noa-trip-planner-a2a:latest}"
    docker build --pull --platform "$demo_platform" --target "test-$adapter" --build-arg "MAS_IMAGE=$mas" "$repo_root/demos/applications/noa"
    docker build --target test -t ioc-noa-demo-ui:test "$demo_root/ui";;
esac
