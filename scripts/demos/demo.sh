#!/usr/bin/env bash
# Native NOA application lifecycle; all adapter setup belongs to the public runtime.
set -Eeuo pipefail
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
common_dir="$(git -C "$repo_root" rev-parse --path-format=absolute --git-common-dir)"
primary_root="$(dirname "$common_dir")"
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$(dirname "$primary_root")/ioc-scale-cf-deployment}"
usage() {
  cat <<'HELP'
usage: make demo name=noa adapter=envoy|shadi infra=docker|mini-kube action=<action>
actions: up, doctor, config, images, build, verify, mcp-verify, status, logs, down
advanced: execution-containers, cf-stop, cf-start, reset, test, register-ce, attach
bootstrap=yes explicitly provisions canonical CFN records once and captures their IDs.
bootstrap=no starts the platform; attach identity=/absolute/identities.json adopts an existing MAS.
recover_mas_id=<exact-id> recovers only an owned pending provisioning receipt.
Docker owner policy: demos/docker-compose/noa/.env; no setup JSON or route tables.
up/attach persist images=local|pull there. build=false reuses acquired images.
HELP
}
case "${1:-}" in --help|help) usage; exit 0;; esac
python="${PYTHON:-python3}"
export PYTHON="$python"
demo="${1:-}"; action="${2:-up}"; adapter="${3:-}"; infra="${4:-docker}"
[[ "$demo" == noa ]] || { usage >&2; exit 2; }
case "$adapter" in ''|envoy|shadi) ;; *) echo 'adapter must be envoy or shadi' >&2; exit 2;; esac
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
demo_root="$repo_root/demos/docker-compose/noa"
demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"
[[ -f "$demo_env_file" ]] || { echo "Copy $demo_root/.env.example to $demo_env_file" >&2; exit 2; }
[[ -f "$cfn_deployment_root/docker-compose.yml" && -f "$cfn_deployment_root/.env" ]] || { echo "Missing configured CF deployment: $cfn_deployment_root" >&2; exit 2; }
owner_adapter="$("$python" "$repo_root/scripts/lib/literal_dotenv.py" --key RUNTIME_ADAPTER "$demo_env_file")"
explicit_adapter="$adapter"
adapter="${adapter:-${owner_adapter:-envoy}}"
case "$adapter" in envoy|shadi) ;; *) echo 'owner RUNTIME_ADAPTER must be envoy or shadi' >&2; exit 2;; esac
case "$action" in
  status|logs|verify|mcp-verify|down|execution-containers|register-ce)
    if [[ -n "$explicit_adapter" && -n "$owner_adapter" && "$adapter" != "$owner_adapter" ]]; then
      echo "Requested adapter differs from the protected installation; use adapter=$owner_adapter for $action." >&2
      exit 2
    fi;;
esac
case "$action" in
  doctor|up|attach|verify|mcp-verify)
    "$python" -c 'import yaml' >/dev/null 2>&1 || { echo "Install demo Python dependencies: python3 -m pip install -r $demo_root/requirements.txt" >&2; exit 2; };;
esac
# Preview is nonsecret and does not change the protected desired installation.
configuration=(--owner "$demo_env_file" --repo "$repo_root" --cf "$cfn_deployment_root" --adapter "$adapter")
[[ -z "${DEMO_IMAGES:-}" ]] || configuration+=(--images "$DEMO_IMAGES")
[[ -z "${DEMO_IDENTITY_FILE:-}" ]] || configuration+=(--identity "$DEMO_IDENTITY_FILE")
if [[ "$action" == attach && -z "${DEMO_IDENTITY_FILE:-}" ]]; then
  echo 'attach requires identity=/absolute/identities.json with all canonical IDs' >&2
  exit 2
fi
configuration_context="$("$python" "$repo_root/scripts/demos/configure_noa.py" "${configuration[@]}" --preview)"
context_key() { printf '%s' "$configuration_context" | "$python" -c 'import json,sys; print(json.load(sys.stdin).get(sys.argv[1], ""))' "$1"; }
identity_file="$(context_key RUNTIME_IDENTITY_FILE)"
identity_directory="$(context_key DEMO_IDENTITY_DIRECTORY)"
external_identity=false
if [[ "$identity_file" != "$identity_directory/identities.json" || -n "${DEMO_IDENTITY_FILE:-}" ]]; then external_identity=true; fi
persist_configuration() {
  local validation=()
  [[ "$external_identity" != true ]] || validation=(--require-identity)
  "$python" "$repo_root/scripts/demos/configure_noa.py" "${configuration[@]}" ${validation[@]+"${validation[@]}"}
}
# Reject partial supplied IDs before any image, platform or owner mutation.
if [[ ( "$action" == up || "$action" == attach ) && "$external_identity" == true ]]; then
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
for key in CF_REGISTRY MEDIATION_CORE_IMAGE FRONTEND_IMAGE SIDECAR_IMAGE TRACEPARENT_WASM_IMAGE SHADI_VERIFIER_IMAGE SHADI_HOST_IMAGE SLIM_MCP_HOST_IMAGE OPERATOR_IMAGE OPERATOR_DOCKER_IMAGE MCP_GUARD_IMAGE; do unset "$key"; done
enforcement_resolve_images "$demo_images"
demo_platform="$(owner DEMO_PLATFORM)"; demo_platform="${demo_platform:-linux/arm64}"
export RUNTIME_ENV="$demo_env_file" DEMO_IDENTITY_DIRECTORY="$identity_directory" RUNTIME_IDENTITY_FILE="$identity_file"
mgmt_url="$(setting DEMO_MGMT_URL)"; mgmt_url="${DEMO_MGMT_URL:-${mgmt_url:-http://localhost:9000}}"
cfn_name="$(setting CFN_NAME)"
cf_project="$(context_key COMPOSE_PROJECT_NAME)"
export COMPOSE_PROJECT_NAME="$cf_project"
native_files=()
while IFS= read -r file; do native_files+=(-f "$file"); done < <(context_key COMPOSE_FILE | "$python" -c 'import os,sys; print("\n".join(sys.stdin.read().strip().split(os.pathsep)))')
compose() {
  "$python" "$repo_root/scripts/demos/configure_noa.py" "${configuration[@]}" --exec docker compose --project-directory "$cfn_deployment_root" --project-name "$cf_project" \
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
runtime() { DEV_BUILD="${1:-false}" bash "$repo_root/scripts/runtime/run-enforcement-proxy-runtime.sh" "$2"; }
preflight() {
  command -v docker >/dev/null
  docker info >/dev/null
  compose config --quiet
  compose --profile '*' config --format json | "$python" "$repo_root/scripts/demos/check_cf_contract.py" "$demo_root/cf-contract.json"
}
wait_until() {
  local label="$1" deadline=$((SECONDS + ${DEMO_WAIT_TIMEOUT:-180})); shift
  until "$@" >/dev/null 2>&1; do
    [[ "$SECONDS" -lt "$deadline" ]] || { echo "Timed out waiting for $label" >&2; return 1; }
    sleep 2
  done
}
http_from_oxp() { compose exec -T oxp-api python -c "import urllib.request; urllib.request.urlopen('$1', timeout=4)"; }
reload_cfn() { compose restart ioc-scale-cfn-svc; compose up -d --wait --no-deps ioc-scale-cfn-svc; }
bind_workspace() {
  local changed
  changed="$("$python" "$demo_root/bootstrap/bootstrap.py" bind --config "$demo_root/config/bootstrap.json" --mgmt "$mgmt_url" --cfn-name "$cfn_name")"
  [[ "$changed" != bound ]] || reload_cfn
}
prepare_helpers() {
  local mas="$(setting DEMO_MAS_IMAGE)" ref
  mas="${mas:-ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest}"
  local refs=("$MCP_GUARD_IMAGE" "$FRONTEND_IMAGE")
  local files=("$repo_root/deployments/docker/Dockerfile.mcp-ingress-guard" "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-frontend")
  if [[ "$demo_images" == pull ]]; then
    for ref in "${refs[@]}"; do docker pull "$ref"; done
  elif [[ "$demo_build" == true || "$action" == build ]]; then
    enforcement_require_buildable "${refs[@]}"
    docker build --platform "$demo_platform" -t "${refs[0]}" -f "${files[0]}" "$repo_root"
    docker build --platform "$demo_platform" -t "${refs[1]}" -f "${files[1]}" "$repo_root/frontend"
  else
    for ref in "${refs[@]}"; do docker image inspect "$ref" >/dev/null; done
  fi
  if [[ "$demo_build" == true || "$action" == build ]]; then
    docker build --pull --platform linux/amd64 --target "$adapter" --build-arg "MAS_IMAGE=$mas" -t "ioc-noa-mas-$adapter:dev" "$demo_root/runtime"
    docker build --platform "$demo_platform" -t ioc-noa-demo-ui:dev "$demo_root/ui"
  else
    docker image inspect "ioc-noa-mas-$adapter:dev" >/dev/null
    docker image inspect ioc-noa-demo-ui:dev >/dev/null
  fi
}
build_runtime_images() {
  local refs=("$MEDIATION_CORE_IMAGE") files=(Dockerfile.ioc-mediation-core) ref i
  refs+=("$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-scaling-enforcement-proxy-operator-docker)")
  files+=(Dockerfile.ioc-operator)
  if [[ "$adapter" == envoy ]]; then
    refs+=("$SIDECAR_IMAGE" "$TRACEPARENT_WASM_IMAGE")
    files+=(Dockerfile.enforcement-proxy-runtime-sidecar Dockerfile.traceparent-wasm)
  else
    refs+=("$SHADI_VERIFIER_IMAGE" "$SHADI_HOST_IMAGE" "$SLIM_MCP_HOST_IMAGE")
    files+=(Dockerfile.ioc-shadi-verifier Dockerfile.ioc-shadi-host Dockerfile.ioc-slim-mcp-host)
  fi
  if [[ "$demo_images" == pull ]]; then
    for ref in "${refs[@]}"; do docker pull "$ref"; done
    return
  fi
  GITHUB_TOKEN="${GITHUB_TOKEN:-$(owner GITHUB_TOKEN)}"
  [[ -n "$GITHUB_TOKEN" ]] || { echo 'GITHUB_TOKEN is required for local private-module builds' >&2; return 2; }
  export GITHUB_TOKEN
  enforcement_require_buildable "${refs[@]}"
  for ((i=0; i<${#refs[@]}; i++)); do
    local target=()
    [[ "${files[$i]}" != Dockerfile.ioc-operator ]] || target=(--target docker-runtime)
    docker build ${target[@]+"${target[@]}"} --secret id=github_token,env=GITHUB_TOKEN -t "${refs[$i]}" \
      -f "$repo_root/deployments/docker/${files[$i]}" "$repo_root"
  done
  unset GITHUB_TOKEN
}
up_platform() {
  compose up -d --wait ioc-scale-db
  compose exec -T ioc-scale-db sh -ec '
    if ! psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT 1 FROM pg_database WHERE datname = '\''cfn_audit'\''" | grep -q 1; then
      psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "CREATE DATABASE cfn_audit"
    fi'
  compose up -d --no-build --wait ioc-scale-cfn-svc oxp-api otel-collector
  compose run --rm -T oxp-clickhouse-init
  wait_until 'OXP API' http_from_oxp 'http://127.0.0.1:8000/api/v1/sessions/?limit=1'
  compose exec -T clickhouse-server sh -ec 'clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --multiquery' < "$demo_root/config/telemetry/otel-logs-compat.sql"
  compose up -d --no-build ioc-scale-cf-mgmt-plane-ui norm embedding mce grouping hierarchical-grouping analysis decision-block stateful-eval
  compose up -d --no-build oxp-rabbitmq-init
  compose up -d --no-build --wait ioc-scale-cf-mgmt-plane-ui
  bind_workspace
}
validate_identity() {
  "$python" - "$demo_root/verification" "$adapter" "$identity_file" "$cf_project" <<'PY'
import sys
sys.path.insert(0, sys.argv[1])
from deployment_identity import load_deployment_identity
load_deployment_identity(sys.argv[2], sys.argv[3], project=sys.argv[4])
PY
}
start_workload() {
  validate_identity
  persist_configuration
  compose up -d --no-build --wait ioc-scale-cf-demo-ce
  reload_cfn
  # Public enrollment builds/acquires the controller and selected adapters,
  # then waits for Active. It creates routes/hosts/credentials and steers apps.
  runtime "$demo_build" up
  # The controller already qualified all governed dependencies. Letting this
  # source-only Compose call recreate them would remove generated steering.
  compose up -d --no-deps --no-build --wait demo-noa-ui frontend
  echo "NOA ready ($adapter). UI http://localhost:18090 | Explorer http://localhost:18091 | CFN UI http://localhost:9001"
}
stop_workload() {
  runtime false down
  local existing service
  existing="$(compose ps --all --services)"
  for service in demo-noa-ui noa noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp mcp-ingress-guard mcp-network; do
    if printf '%s\n' "$existing" | grep -Fxq "$service"; then compose rm --stop --force "$service"; fi
  done
}
case "$action" in
  config) compose config --quiet; compose config --services;;
  images) compose config --images | sort -u;;
  doctor) preflight; echo 'Native configuration and CF contract validated; live enforcement still requires up and verify.';;
  status) compose ps --all; runtime false status;;
  logs) compose logs --follow --tail 100;;
  build) preflight; prepare_helpers; build_runtime_images;;
  up)
    trap 'echo "NOA startup failed; application data and volumes retained." >&2' ERR
    preflight; prepare_helpers; persist_configuration; up_platform
    if [[ "$demo_bootstrap" == no ]]; then
      echo 'Platform ready. Supply complete canonical identities with action=attach identity=/absolute/identities.json; register and associate the CE explicitly.'
    else
      if [[ "$external_identity" == true ]]; then
        "$python" "$repo_root/scripts/demos/attach_noa.py" --adapter "$adapter" --identity "$identity_file" --project "$cf_project" --output "$identity_directory"
      else
        recover=(); [[ -z "${DEMO_RECOVER_MAS_ID:-}" ]] || recover=(--recover-mas-id "$DEMO_RECOVER_MAS_ID")
        "$python" "$demo_root/bootstrap/provision.py" --platform docker --project "$cf_project" --adapter "$adapter" \
          --config "$demo_root/config/bootstrap.json" --output "$identity_directory" --mgmt "$mgmt_url" --cfn-name "$cfn_name" --defer-ce-association ${recover[@]+"${recover[@]}"}
        persist_configuration
        compose up -d --no-build --wait ioc-scale-cf-demo-ce
        "$python" "$demo_root/bootstrap/provision.py" --platform docker --project "$cf_project" --adapter "$adapter" \
          --config "$demo_root/config/bootstrap.json" --output "$identity_directory" --mgmt "$mgmt_url" --cfn-name "$cfn_name"
      fi
      start_workload
    fi;;
  attach)
    [[ -n "${DEMO_IDENTITY_FILE:-}" ]] || { echo 'attach requires identity=/absolute/identities.json with all canonical IDs' >&2; exit 2; }
    preflight
    validate_identity
    "$python" "$repo_root/scripts/demos/attach_noa.py" --adapter "$adapter" --identity "$identity_file" --project "$cf_project" --output "$identity_directory"
    persist_configuration
    start_workload;;
  register-ce)
    [[ -f "$identity_directory/mas-id" && -f "$identity_directory/ce-config.json" ]] || { echo 'Prepare the complete identity artifact with attach first.' >&2; exit 2; }
    persist_configuration
    compose up -d --no-build --wait ioc-scale-cf-demo-ce;;
  down) stop_workload;;
  cf-stop) compose stop ioc-scale-cfn-svc;;
  cf-start) compose up -d --wait --no-deps ioc-scale-cfn-svc;;
  reset) compose exec -T postgres psql -U postgres -d ioc_enforcement_proxy -c 'TRUNCATE TABLE audit_records';;
  execution-containers)
    services=(noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp)
    compose ps -q "${services[@]}";;
  verify)
    audit_since="$("$python" -c 'from datetime import datetime,timezone; print(datetime.now(timezone.utc).isoformat())')"
    qualification_status=0
    if [[ "$adapter" == shadi ]]; then checks=(verify_shadi.py enforcement.py mcp_shadi.py)
    else checks=(verify.py enforcement.py sdk_events.py); fi
    for check in "${checks[@]}"; do NOA_ADAPTER="$adapter" "$python" "$demo_root/verification/$check" || qualification_status=$?; done
    if [[ "$qualification_status" == 0 ]]; then
      qualify_audits "$audit_since" || qualification_status=$?
    fi
    exit "$qualification_status";;
  mcp-verify)
    [[ "$adapter" == shadi ]] || { echo 'mcp-verify requires adapter=shadi' >&2; exit 2; }
    audit_since="$("$python" -c 'from datetime import datetime,timezone; print(datetime.now(timezone.utc).isoformat())')"
    "$python" "$demo_root/verification/mcp_shadi.py"
    qualify_audits "$audit_since";;
  test)
    mas="$(setting DEMO_MAS_IMAGE)"; mas="${mas:-ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest}"
    docker build --pull --platform linux/amd64 --target "test-$adapter" --build-arg "MAS_IMAGE=$mas" "$demo_root/runtime"
    docker build --target test -t ioc-noa-demo-ui:test "$demo_root/ui";;
esac
