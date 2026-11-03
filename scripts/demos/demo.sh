#!/usr/bin/env bash
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$repo_root/../ioc-scale-cf-deployment}"

usage() {
  echo "usage: make demo name=noa adapter=<shadi|envoy|openshell> infra=<docker|mini-kube> action=<action>"
  echo "OpenShell: Docker only; up, verify, down, doctor, config, status; automatic setup, native HTTP clients."
  echo "actions: up (default), doctor, config, images, build, verify, mcp-verify (shadi/Docker), status, logs, down"
  echo "advanced: execution-containers, cf-stop, cf-start, reset"
  echo "live onboarding: bootstrap=no starts the platform only; then register-ce and attach mas_id=<uuid> (see the NOA README)"
  echo "NOA: native Envoy governs MAS A2A/LLM/MCP; SHADi governs ingress/A2A plus native MCP tools/call. Additional action: test."
  echo "defaults: adapter=envoy infra=docker images=local build=true (local enforcement builds at dev)"
  echo "images=pull downloads published enforcement images using CF_REGISTRY and ENFORCEMENT_* tags (default latest)"
  echo "build=false reuses demo helper images; with images=local it also reuses enforcement images"
  echo "Docker and Minikube support NOA with adapter=envoy or adapter=shadi."
}
if [ "${1:-}" = --help ] || [ "${1:-}" = help ]; then usage; exit 0; fi
demo="${1:-}"; action="${2:-up}"
default_adapter=shadi
if [ "$demo" = noa ]; then default_adapter=envoy; fi
adapter="${3:-${ADAPTER:-$default_adapter}}"
infra="${4:-docker}"
demo_build="${DEMO_BUILD:-true}"
# bootstrap=no leaves the MAS and its Cognition Engine to be created in the CFN UI.
demo_bootstrap="${DEMO_BOOTSTRAP:-yes}"
case "$adapter" in shadi|envoy|openshell) ;; *) echo "ADAPTER must be shadi, envoy or openshell" >&2; exit 2 ;; esac
case "$infra" in docker|mini-kube) ;; *) echo "infra must be docker or mini-kube" >&2; exit 2 ;; esac
case "$demo_build" in true|false) ;; *) echo "build must be true or false" >&2; exit 2 ;; esac
case "$demo_bootstrap" in yes|no) ;; *) echo "bootstrap must be yes or no" >&2; exit 2 ;; esac
case "$demo" in noa-trip-planner|noa-a2a) echo "Use make demo name=noa adapter=$adapter; the old NOA demos are retired" >&2; exit 2 ;; financial-assistant) echo "The Financial Assistant demo was removed; use make demo name=noa" >&2; exit 2 ;; esac
case "$demo" in noa) demo_root="$repo_root/demos/docker-compose/noa" ;; *) usage >&2; exit 2 ;; esac
if [ "$adapter" = openshell ]; then
  [ "$infra" = docker ] || { echo "OpenShell NOA supports infra=docker only" >&2; exit 2; }
  exec python3 "$repo_root/scripts/demos/noa_openshell.py" "$action"
fi
if [ "$infra" = mini-kube ]; then
  case "$action" in config) action=template ;; up|build|verify|doctor|status|logs|template|port-forward|images|down|register-ce|attach|cf-stop|cf-start|reset|execution-containers|test|approve-local|revoke-local) ;; *) echo "Unsupported Kubernetes demo action: $action" >&2; exit 2 ;; esac
  export DEMO_BUILD="$demo_build" DEMO_ADAPTER="$adapter" DEMO_BOOTSTRAP="$demo_bootstrap"
  exec bash "$repo_root/scripts/demos/run-noa-mini-kube.sh" "$action"
fi
case "$action" in config|images|build|up|verify|mcp-verify|down|execution-containers|cf-stop|cf-start|reset|doctor|status|logs|test|register-ce|attach) ;; *) usage >&2; exit 2 ;; esac

demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"
# What the demo assumes from the CF stack (see check_cf_contract.py). The Compose project is the CF stack's, pinned
# like its own scripts do, so the demo joins that stack's network whatever the checkout directory is called.
cf_contract="$demo_root/cf-contract.json"
cf_project="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["project"])' "$cf_contract")"

test -d "$cfn_deployment_root" || { echo "missing sibling checkout: $cfn_deployment_root" >&2; exit 2; }
demo_compose_dir="$demo_root/compose"
test -f "$demo_compose_dir/compose.yaml" || { echo "missing demo compose: $demo_compose_dir/compose.yaml" >&2; exit 2; }
test -f "$demo_env_file" || { echo "missing demo configuration: copy $demo_root/.env.example to $demo_root/.env" >&2; exit 2; }
test -f "$cfn_deployment_root/.env" || { echo "missing CF configuration: $cfn_deployment_root/.env" >&2; exit 2; }
demo_platform="${DEMO_PLATFORM:-$(awk -F= '$1 == "DEMO_PLATFORM" { print $2; exit }' "$demo_env_file")}"
state_volume="${DEMO_STATE_VOLUME:-ioc-scale-demo-$demo-state}"
mgmt_url="${DEMO_MGMT_URL:-http://localhost:9000}"
# Binds the workspace to the CFN and creates the MAS, on the host against the published management plane: standard
# library only, so there is no image to build for it.
bootstrap_script="$repo_root/demos/docker-compose/noa/bootstrap/bootstrap.py"

# The same image resolver is used by the local runtime and Minikube.
source "$repo_root/scripts/lib/enforcement-images.sh"
ENFORCEMENT_ENV_FILES=("$cfn_deployment_root/.env" "$demo_env_file")
ENFORCEMENT_LOCAL_ENV_FILES=("$demo_env_file")
dotenv_value() {
  if [ "$#" -gt 1 ]; then enforcement_dotenv "$@"
  else enforcement_dotenv "$1" "${ENFORCEMENT_ENV_FILES[@]}"; fi
}
setting() { enforcement_setting "$@"; }
demo_images="$(setting DEMO_IMAGES)"
demo_images="${demo_images:-local}"
enforcement_resolve_images "$demo_images"
export DEMO_MEDIATION_IMAGE="$MEDIATION_CORE_IMAGE" DEMO_EXPLORER_IMAGE="$FRONTEND_IMAGE"
export DEMO_SIDECAR_IMAGE="$SIDECAR_IMAGE" DEMO_WASM_IMAGE="$TRACEPARENT_WASM_IMAGE"
export DEMO_SHADI_VERIFIER_IMAGE="$SHADI_VERIFIER_IMAGE" DEMO_SHADI_HOST_IMAGE="$SHADI_HOST_IMAGE"
# These upstream images remain published in both modes. Shell > demo .env > CF .env > default.
noa_mas_image="$(setting DEMO_MAS_IMAGE)"
noa_mas_image="${noa_mas_image:-ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest}"
noa_ce_tag="$(setting CF_DEMO_CE_TAG)"; noa_ce_tag="${noa_ce_tag:-latest}"
noa_event_image="$(setting DEMO_EVENT_EXPORTER_IMAGE)"
event_registry="$(setting OXP_REGISTRY)"; event_registry="${event_registry:-ghcr.io/cisco-eti/oxp/container-images}"
event_tag="$(setting NOA_EVENT_EXPORTER_TAG)"; event_tag="${event_tag:-$(setting DEMO_EVENT_EXPORTER_TAG)}"
noa_event_image="${noa_event_image:-$event_registry/event-exporter:${event_tag:-latest}}"
# CFN_NAME narrows which online CFN the workspace is bound to; the CF .env sets the name the CFN registers with.
cfn_name="${CFN_NAME:-$(dotenv_value CFN_NAME)}"

compose() {
  local selected="${COMPOSE_ADAPTER:-$adapter}"
  local container_prefix=ioc-scale-demo-noa
  local config_root="$demo_root/config"
  local project_root="$cfn_deployment_root"
  # The common NOA overlay (CE, realtime events, audit services), then the adapter overlay.
  local files=(-f "$cfn_deployment_root/docker-compose.yml" -f "$demo_compose_dir/compose.yaml")
  if [ "$selected" = shadi ]; then
    files+=(-f "$demo_compose_dir/compose.shadi.yaml")
  else files+=(-f "$demo_compose_dir/compose.envoy.yaml"); fi
  if [ -n "${DEMO_COMPOSE_OVERRIDE:-}" ]; then
    files+=(-f "$DEMO_COMPOSE_OVERRIDE")
  fi
  # DOCKER_DEFAULT_PLATFORM comes from the CF .env and selects the platform of the CF images
  # (their Compose reads it). Every demo service sets platform: ${DEMO_PLATFORM} explicitly,
  # so the CF value never reaches a demo image.
  local compose_environment=(COMPOSE_PROFILES=demo-ce)
  # Compose rejects a build whose DOCKER_DEFAULT_PLATFORM is outside the service's platform, so
  # builds run for the demo platform; the CF value is only needed by the other commands.
  if [ "${1:-}" = build ]; then compose_environment+=("DOCKER_DEFAULT_PLATFORM=$demo_platform"); fi
  NOA_DEMO_ROOT="$demo_root" DEMO_EVENT_EXPORTER_IMAGE="$noa_event_image" DEMO_MAS_IMAGE="$noa_mas_image" CF_DEMO_CE_TAG="$noa_ce_tag" DEMO_CE_NAME=noa-demo-ce \
    DEMO_CE_CONFIG_FILE="${DEMO_CONTENT_CONFIG:-$config_root/config.json}" \
    DEMO_STATE_VOLUME="$state_volume" DEMO_ADAPTER="$selected" DEMO_SCENARIO="$demo" DEMO_CONTAINER_PREFIX="$container_prefix" DEMO_PROXY_ROOT="$repo_root" DEMO_ROOT="$demo_root" DEMO_PLATFORM="$demo_platform" \
    env "${compose_environment[@]}" docker compose -p "$cf_project" --env-file "$cfn_deployment_root/.env" --env-file "$demo_env_file" --project-directory "$project_root" \
      "${files[@]}" "$@"
}

preflight() {
  command -v docker >/dev/null || { echo "Install Docker with the Compose plugin" >&2; return 2; }
  command -v python3 >/dev/null || { echo "Install Python 3 for demo verification" >&2; return 2; }
  COMPOSE_PROFILES= docker compose version >/dev/null
  docker info >/dev/null
  # Validate interpolated configuration without printing credentials to the terminal.
  compose config --quiet
  # The rendered CF stack still offers what the demo overlays and this launcher rely on (services, ports, profile,
  # and the .env values the CF Compose hands to oxp-api); a drift otherwise shows up late, at the first decision.
  # All profiles, because the overlays move some CF services (the demo CE) to a profile that is off by default.
  compose --profile "*" config --format json | python3 "$repo_root/scripts/demos/check_cf_contract.py" "$cf_contract" || return 2
}

build_preflight() {
  test -n "${GITHUB_TOKEN:-}" || { echo "export GITHUB_TOKEN with read access to the private CF module (or use images=pull, or build=false with existing local images)" >&2; return 2; }
  local refs=("$MEDIATION_CORE_IMAGE" "$FRONTEND_IMAGE" "$MCP_GUARD_IMAGE")
  if [ "$adapter" = shadi ]; then refs+=("$SHADI_VERIFIER_IMAGE" "$SHADI_HOST_IMAGE" "$SLIM_MCP_HOST_IMAGE")
  else refs+=("$SIDECAR_IMAGE" "$TRACEPARENT_WASM_IMAGE"); fi
  enforcement_require_buildable "${refs[@]}"
}

boot_failure() {
  trap - ERR
  echo "Demo startup failed ($demo/$adapter). Data volumes were retained." >&2
  echo "Inspect with: make demo name=$demo adapter=$adapter action=status or action=logs" >&2
  echo "Fixed CF names/ports are shared; stop competing demo stacks explicitly before switching demos." >&2
  compose ps --all >&2 || true
}

ensure_cfn_audit_database() {
  compose up -d --wait ioc-scale-db
  compose exec -T ioc-scale-db sh -ec '
    if ! psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT 1 FROM pg_database WHERE datname = '\''cfn_audit'\''" | grep -q 1; then
      psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "CREATE DATABASE cfn_audit"
    fi
  '
}

build_image() {
  docker build "$@"
}

build_shared_runtime() {
  build_image --platform "$demo_platform" -t "$MCP_GUARD_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.mcp-ingress-guard" "$repo_root"
  if [ "$adapter" = shadi ]; then
    build_image --secret id=github_token,env=GITHUB_TOKEN -t "$DEMO_SHADI_VERIFIER_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.ioc-shadi-verifier" "$repo_root"
    build_image -t "$DEMO_SHADI_HOST_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.ioc-shadi-host" "$repo_root"
    build_image -t "$SLIM_MCP_HOST_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.ioc-slim-mcp-host" "$repo_root"
  else
    build_image --secret id=github_token,env=GITHUB_TOKEN -t "$DEMO_SIDECAR_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" "$repo_root"
    build_image -t "$DEMO_WASM_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.traceparent-wasm" "$repo_root"
  fi
  build_image --secret id=github_token,env=GITHUB_TOKEN -t "$DEMO_MEDIATION_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.ioc-mediation-core" "$repo_root"
  build_image -t "$DEMO_EXPLORER_IMAGE" -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-frontend" "$repo_root/frontend"
}

build_demo_runtime() {
  # Compose checks the platform of every service it can build against DOCKER_DEFAULT_PLATFORM, and no single value fits
  # here: the SHADi runtime layers on the published application image, which is amd64 only, so its services are pinned
  # to linux/amd64, while the UI follows DEMO_PLATFORM. Both are built with docker, as the services define them.
  if [ "$adapter" = shadi ]; then
    build_image --pull --platform linux/amd64 --target shadi --build-arg "MAS_IMAGE=$noa_mas_image" -t ioc-noa-mas-shadi:dev "$demo_root/runtime"
  else
    build_image -t ioc-demo-envoy-setup:dev "$demo_root/envoy-setup"
  fi
  build_image --platform "$demo_platform" -t ioc-noa-demo-ui:dev "$demo_root/ui"
}

prepare_images() {
  if [ "$demo_images" = pull ]; then
    local services=(enforcement-mediation-core enforcement-explorer-ui mcp-ingress-guard)
    if [ "$adapter" = shadi ]; then services+=(enforcement-shadi-verifier demo-credentials noa-mcp-host)
    else services+=(enforcement-sidecar-init enforcement-traceparent-init); fi
    # Fetch even a cached mutable tag; fail before building helpers or changing running services.
    compose pull --policy always "${services[@]}"
  elif [ "$demo_build" = true ] || [ "$action" = build ]; then
    build_preflight; build_shared_runtime
  fi
  if [ "$demo_build" = true ] || [ "$action" = build ]; then build_demo_runtime; fi
}

ensure_noa_otel_logs_schema() {
  compose exec -T clickhouse-server sh -ec '
    clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --multiquery
  ' < "$demo_root/config/telemetry/otel-logs-compat.sql"
}

# Waits for services whose image has no healthcheck (OXP is CF's; the audit service is distroless).
# Both probes run inside oxp-api, which has Python and shares the default network.
wait_until() {
  local what="$1" deadline=$((SECONDS + ${DEMO_WAIT_TIMEOUT:-180}))
  shift
  until "$@" >/dev/null 2>&1; do
    if [ "$SECONDS" -ge "$deadline" ]; then echo "Timed out waiting for $what" >&2; return 1; fi
    sleep 2
  done
}
http_ready_from_oxp() {
  compose exec -T oxp-api python -c "import urllib.request; urllib.request.urlopen('$1', timeout=4)"
}

# The rest of the CF deployment that no demo service depends on: the management plane UI (CFN UI)
# and the OXP analysis pipeline. The workers are amd64-only and have no healthcheck, so they are
# started without waiting; the UI is waited for. oxp-rabbitmq-init is a one-shot.
cf_platform_workers=(norm embedding mce grouping hierarchical-grouping analysis decision-block stateful-eval)
up_cf_platform_services() {
  compose up -d --no-build ioc-scale-cf-mgmt-plane-ui "${cf_platform_workers[@]}"
  compose up -d --no-build oxp-rabbitmq-init
  compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" ioc-scale-cf-mgmt-plane-ui
}

# The MAS ID in the state volume, which the CE and the Envoy preparer read. The launcher writes it after the
# bootstrap (or the chosen one with bootstrap=no, and clears a stale one on up); a throwaway container is the only
# thing that writes it. Creating the CE container, not starting it, makes Compose create the volume.
mas_state() {
  compose up --no-start --no-build --no-deps --no-recreate ioc-scale-cf-demo-ce >/dev/null
  case "$1" in
    clear) docker run --rm -v "$state_volume:/demo-state" --entrypoint sh postgres:17-alpine -c 'rm -f /demo-state/mas-id' ;;
    *) docker run --rm -v "$state_volume:/demo-state" -e "MAS_ID=$1" --entrypoint sh postgres:17-alpine -c 'printf "%s\n" "$MAS_ID" > /demo-state/mas-id' ;;
  esac
}

# bootstrap=no: bind the demo workspace to the online CFN, which the bootstrap otherwise does. The CFN UI
# cannot: its edit-workspace dialog sent nothing in the walkthrough, and without the binding the management
# plane refuses to associate any CE with a MAS ("MAS belongs to a workspace on a different CFN than the CE").
# The CFN reads its workspace only at startup, so it is reloaded after a change. CFN_NAME narrows the choice.
bind_workspace() {
  local changed
  changed="$(python3 "$bootstrap_script" bind --config "$demo_root/config/bootstrap.json" --mgmt "$mgmt_url" --cfn-name "$cfn_name")"
  if [ "$changed" = bound ]; then
    echo "Workspace bound to the CFN."
    reload_cfn
  fi
}

# Reads the MAS list of the management plane (published on the host). With one MAS and no mas_id it
# picks that one; it fails when the id is unknown and warns when the MAS has no Cognition Engine.
resolve_mas_id() {
  local requested="${DEMO_MAS_ID:-}" listing match count
  listing="$(python3 - "$mgmt_url" <<'PY'
import json, sys, urllib.request
base = sys.argv[1].rstrip("/")
def get(path):
    with urllib.request.urlopen(base + path, timeout=5) as response:
        return json.load(response)
for workspace in get("/api/workspaces")["workspaces"]:
    for mas in get("/api/workspaces/%s/multi-agentic-systems" % workspace["id"])["systems"]:
        print("\t".join([mas["id"], mas["name"], str(len(mas.get("agents") or [])),
                         str(len(mas.get("cognition_engines") or [])), str(bool(workspace.get("cfn_id")))]))
PY
  )" || { echo "Cannot read the MAS list from the management plane at $mgmt_url" >&2; return 1; }
  count="$(printf '%s\n' "$listing" | grep -c . || true)"
  if [ -n "$requested" ]; then
    printf '%s' "$requested" | grep -Eq '^[0-9a-fA-F-]{36}$' || { echo "mas_id must be the MAS UUID shown in the CFN UI" >&2; return 1; }
    match="$(printf '%s\n' "$listing" | awk -F'\t' -v id="$requested" '$1 == id')"
    [ -n "$match" ] || { echo "MAS $requested is not in the management plane; create it in the CFN UI first" >&2; return 1; }
  else
    [ "$count" = 1 ] || { echo "Pass mas_id=<uuid>: the management plane lists $count MAS" >&2; return 1; }
    match="$listing"
  fi
  local mas_name mas_agents mas_ces workspace_bound
  IFS=$'\t' read -r resolved_mas_id mas_name mas_agents mas_ces workspace_bound <<<"$match"
  echo "MAS $mas_name ($resolved_mas_id): $mas_agents agents, $mas_ces Cognition Engines" >&2
  if [ "$mas_ces" = 0 ]; then echo "warning: no Cognition Engine is associated with this MAS; associate the demo CE in the CFN UI" >&2; fi
  if [ "$workspace_bound" != True ]; then echo "warning: the workspace is not bound to a CFN" >&2; fi
}

up_noa() {
  # Switching adapters removes only the previous NOA transport/workload path.
  # Shared CF/OXP services, audit data and named volumes are retained.
  local previous
  for previous in envoy shadi; do
    if [ "$previous" != "$adapter" ]; then stop_noa_path "$previous"; fi
  done
  ensure_cfn_audit_database
  if [ "$demo_bootstrap" = no ]; then
    # The MAS and the CE come later, from the CFN UI: stop whatever an earlier run left behind.
    stop_noa_path "$adapter"
    compose rm --stop --force ioc-scale-cf-demo-ce
    mas_state clear
    # Nothing in the platform depends on the CFN, and the CFN UI needs it online to show it.
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" ioc-scale-cfn-svc oxp-api otel-collector
  else
    # Register the MAS before specialists start governed MCP discovery.
    reset_mcp_boundary
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" ioc-scale-cf-demo-ce oxp-api otel-collector noa-mcp
  fi
  # CF's OXP session columns: a one-shot job that waits for the collector's table.
  compose run --rm -T oxp-clickhouse-init
  wait_until "the OXP API" http_ready_from_oxp "http://127.0.0.1:8000/api/v1/sessions/?limit=1"
  ensure_noa_otel_logs_schema
  if [ "$demo_bootstrap" = yes ]; then
    # Binds the workspace, creates the MAS with its agents and associates the CE (which must be registered).
    local mas_id
    mas_id="$(python3 "$bootstrap_script" ensure --config "$demo_root/config/bootstrap.json" --mgmt "$mgmt_url" --cfn-name "$cfn_name")"
    echo "demo MAS ready: $mas_id"
    mas_state "$mas_id"
    reload_cfn
  fi
  up_cf_platform_services
  if [ "$demo_bootstrap" = no ]; then
    bind_workspace
    up_audit_services
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" enforcement-explorer-ui
    echo "Platform ready (bootstrap=no). CFN UI: http://localhost:9001 | Explorer: http://localhost:18091"
    echo "Next: create the MAS in the CFN UI, run action=register-ce, associate the CE in the UI, then action=attach mas_id=<uuid>."
    return 0
  fi
  up_noa_workload
}

# The CFN reads its workspace only at startup, and the MAS and CE association are written after the
# CFN has registered, so reload it once before any decision is requested.
reload_cfn() {
  compose restart ioc-scale-cfn-svc
  compose up -d --wait --no-deps ioc-scale-cfn-svc
}

# The sidecar and the verifier queue audit records to this service, so it must answer first.
up_audit_services() {
  compose up -d --no-build --no-deps --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" enforcement-postgres
  compose up -d --no-build --no-deps enforcement-mediation-core
  wait_until "the audit service" http_ready_from_oxp "http://enforcement-mediation-core:8082/v1/audit-records?page_size=1"
}

# The adapter workload. It needs the MAS ID in the state volume: the Envoy preparer and the CE read it.
mcp_boundary_reset=false
reset_mcp_boundary() {
  [ "$mcp_boundary_reset" = false ] || return 0
  local receiver=enforcement-envoy
  if [ "$adapter" = shadi ]; then receiver=noa-mcp-host; fi
  # A restarted anchor owns a fresh namespace. Recreate the receiver, backend
  # and initializer together, retaining the anchor and all shared state/data.
  # The caller has already prepared images; do this only once per invocation.
  compose rm --stop --force "$receiver" noa-mcp mcp-ingress-guard
  mcp_boundary_reset=true
}

up_noa_workload() {
  reset_mcp_boundary
  if [ "$adapter" = shadi ]; then
    # Refresh development certs before trusted hosts cache their TLS config.
    compose up --no-deps --exit-code-from demo-credentials demo-credentials
    compose up -d --no-deps --force-recreate enforcement-shadi-verifier
    compose rm --stop --force noa-caller-host noa-planner-host noa-moderator-host noa-schedule-agent-host noa-itinerary-agent-host noa-concierge-agent-host
    compose rm --stop --force noa-schedule-mcp-host noa-itinerary-mcp-host noa-concierge-mcp-host
  fi
  up_audit_services
  compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" demo-noa-ui enforcement-explorer-ui
  if [ "$adapter" = envoy ]; then
    echo "NOA ready ($adapter). UI: http://localhost:18090 | CFN UI: http://localhost:9001 | MAS API: internal; Envoy mediates MAS calls"
  else
    echo "NOA ready ($adapter). UI: http://localhost:18090 | CFN UI: http://localhost:9001 | API: http://localhost:18095"
  fi
}

stop_noa_path() {
  local selected="$1" service existing
  local services=(demo-noa-ui noa noa-mcp)
  services+=(noa-llm noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent)
  if [ "$selected" = shadi ]; then
    services+=(noa-caller-host noa-planner-host noa-moderator-host noa-schedule-agent-host noa-itinerary-agent-host noa-concierge-agent-host noa-schedule-mcp-host noa-itinerary-mcp-host noa-concierge-mcp-host noa-mcp-host enforcement-shadi-verifier demo-credentials)
  else services+=(enforcement-envoy enforcement-envoy-config enforcement-sidecar-init enforcement-traceparent-init); fi
  services+=(mcp-ingress-guard mcp-network)
  existing="$(COMPOSE_ADAPTER="$selected" compose ps --all --services)"
  # Before receiver creation a failed startup may leave only the backend,
  # anchor and guard. Clean those too, unless the other adapter owns the path.
  if [ "$selected" = envoy ] && ! printf '%s\n' "$existing" | grep -Fxq enforcement-envoy &&
       printf '%s\n' "$existing" | grep -Fxq enforcement-shadi-verifier; then return 0; fi
  if [ "$selected" = shadi ] && ! printf '%s\n' "$existing" | grep -Fxq enforcement-shadi-verifier &&
       printf '%s\n' "$existing" | grep -Fxq enforcement-envoy; then return 0; fi
  for service in "${services[@]}"; do
    if printf '%s\n' "$existing" | grep -Fxq "$service"; then
      COMPOSE_ADAPTER="$selected" compose rm --stop --force "$service"
    fi
  done
}

restart_adapter() {
  if [ "$adapter" = shadi ]; then compose restart enforcement-shadi-verifier
  else compose restart enforcement-envoy
  fi
}

case "$action" in
  images)
    # Inspect only the dependency closure actually booted by this demo. Never
    # print Compose environments (provider/build credentials may be present).
    roots=demo-noa-ui
    roots="$roots,enforcement-explorer-ui,ioc-scale-cf-mgmt-plane-ui,$(IFS=,; echo "${cf_platform_workers[*]}")"
    compose config --format json | python3 -c '
import json, sys
services = json.load(sys.stdin)["services"]
selected = set()
def visit(name):
    if name in selected:
        return
    selected.add(name)
    for dependency in services[name].get("depends_on", {}):
        visit(dependency)
for name in sys.argv[1].split(","):
    visit(name)
for name in sorted(selected):
    service = services[name]
    print(name + "\t" + service["image"] + "\t" + service.get("platform", "default"))
' "$roots"
    ;;
  config)
    compose config --quiet; compose config --services ;;
  doctor)
    preflight
    echo "Configuration, Docker and the CF contract ready: $demo/$adapter. This does not qualify live enforcement."
    echo "Local enforcement builds require GITHUB_TOKEN; images=pull uses published images. build=false reuses helpers."
    ;;
  status) compose ps --all ;;
  logs) compose logs --follow --tail 100 ;;
  build)
    preflight
    prepare_images
    ;;
  up)
    trap boot_failure ERR
    preflight
    # Retire only the recorded third-adapter installation before switching NOA.
    openshell_state="${NOA_OPENSHELL_STATE_DIRECTORY:-$demo_root/.local/openshell}"
    if [ -f "$openshell_state/installation.env" ]; then
      python3 "$repo_root/scripts/demos/noa_openshell.py" down
    fi
    prepare_images
    up_noa
    trap - ERR
    ;;
  verify)
    qualification_status=0
    if [ "$adapter" = shadi ]; then
      NOA_ADAPTER=shadi python3 "$demo_root/verification/verify_shadi.py" || qualification_status=$?
      NOA_ADAPTER=shadi python3 "$demo_root/verification/enforcement.py" || qualification_status=$?
      python3 "$demo_root/verification/mcp_shadi.py" || qualification_status=$?
    else
      NOA_ADAPTER="$adapter" python3 "$demo_root/verification/verify.py" || qualification_status=$?
      if [ "$adapter" = envoy ]; then
        NOA_ADAPTER=envoy python3 "$demo_root/verification/enforcement.py" || qualification_status=$?
        # MCP and model-request BLOCKs are judged from the SDK's events.
        python3 "$demo_root/verification/sdk_events.py" || qualification_status=$?
      fi
    fi
    exit "$qualification_status"
    ;;
  mcp-verify)
    [ "$adapter" = shadi ] || { echo "mcp-verify tests the native SLIM sender; use adapter=shadi" >&2; exit 2; }
    python3 "$demo_root/verification/mcp_shadi.py"
    ;;
  execution-containers)
    if [ "$adapter" = envoy ]; then
      compose ps -q noa noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp
    else
      compose ps -q noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp
    fi
    ;;
  register-ce)
    # bootstrap=no: start the CE now, so it registers itself in the CFN while the audience watches.
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" ioc-scale-cf-demo-ce
    echo "CE registered. Associate it with the MAS in the CFN UI, then run action=attach."
    ;;
  attach)
    # bootstrap=no: bind the MAS created in the CFN UI to the proxy and start the workload.
    resolve_mas_id
    existing="$(compose ps --all --services)"
    other_adapter=shadi
    other_receiver=enforcement-shadi-verifier
    if [ "$adapter" = shadi ]; then other_adapter=envoy; other_receiver=enforcement-envoy; fi
    if printf '%s\n' "$existing" | grep -Fxq "$other_receiver"; then
      echo "The other NOA adapter is present; use action=up for a prepared adapter cutover, or adapter=$other_adapter action=down first." >&2
      exit 2
    fi
    stop_noa_path "$adapter"
    mas_state "$resolved_mas_id"
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" ioc-scale-cf-demo-ce
    reload_cfn
    reset_mcp_boundary
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" noa-mcp
    up_noa_workload
    ;;
  cf-stop) compose stop ioc-scale-cfn-svc ;;
  cf-start)
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    # The cached gRPC channel may remain in reconnect backoff after CFN restarts.
    # Restart the adapter so the next demo beat dials the healthy CFN immediately.
    restart_adapter
    ;;
  reset) compose exec -T enforcement-postgres psql -U postgres -d ioc_enforcement_proxy -c 'TRUNCATE TABLE audit_records' ;;
  down)
    stop_noa_path "$adapter"
    ;;
  test)
    # The application is the published image and has its own tests in oxp-sample-apps; here only the demo's code.
    if [ "$adapter" = shadi ]; then
      docker build --pull --platform linux/amd64 --target test-shadi --build-arg "MAS_IMAGE=$noa_mas_image" -f "$demo_root/runtime/Dockerfile" "$demo_root/runtime"
    fi
    docker build --target test -t ioc-noa-demo-ui:test "$demo_root/ui"
    ;;
esac
