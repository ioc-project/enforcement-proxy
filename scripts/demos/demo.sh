#!/usr/bin/env bash
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$repo_root/../ioc-scale-cf-deployment}"
# OXP event exporter (cisco-eti/ioc-scaling-oxp, event-exporter) from main, like the OXP API image;
# DEMO_EVENT_EXPORTER_SOURCE may point to a local checkout of that directory instead.
event_exporter_source="${DEMO_EVENT_EXPORTER_SOURCE:-https://github.com/cisco-eti/ioc-scaling-oxp.git#main:event-exporter}"

usage() {
  echo "usage: make demo name=noa adapter=<shadi|envoy> infra=<docker|k8s> action=<action>"
  echo "actions: up (default), doctor, config, images, build, verify, status, logs, down"
  echo "advanced: execution-containers, cf-stop, cf-start, reset"
  echo "live onboarding: bootstrap=no starts the platform only; then register-ce and attach mas_id=<uuid> (see the NOA README)"
  echo "NOA: native Envoy governs MAS A2A/LLM/MCP; SHADi demo runtime governs ingress/A2A. Additional action: test."
  echo "defaults: adapter=shadi infra=docker build=true; build=false reuses local images"
  echo "Kubernetes demos are not implemented. Each Docker demo boots its required shared stack."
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
case "$adapter" in shadi|envoy) ;; *) echo "ADAPTER must be shadi or envoy" >&2; exit 2 ;; esac
case "$infra" in docker) ;; k8s) echo "Kubernetes demos are not implemented; see demos/k8s/README.md. No Docker fallback." >&2; exit 2 ;; *) echo "infra must be docker or k8s" >&2; exit 2 ;; esac
case "$demo_build" in true|false) ;; *) echo "build must be true or false" >&2; exit 2 ;; esac
case "$demo_bootstrap" in yes|no) ;; *) echo "bootstrap must be yes or no" >&2; exit 2 ;; esac
case "$demo" in noa-trip-planner|noa-a2a) echo "Use make demo name=noa adapter=$adapter; the old NOA demos are retired" >&2; exit 2 ;; financial-assistant) echo "The Financial Assistant demo was removed; use make demo name=noa" >&2; exit 2 ;; esac
case "$demo" in noa) demo_root="$repo_root/demos/docker-compose/noa" ;; *) usage >&2; exit 2 ;; esac
case "$action" in config|images|build|up|verify|down|execution-containers|cf-stop|cf-start|reset|doctor|status|logs|test|register-ce|attach) ;; *) usage >&2; exit 2 ;; esac

demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"

test -d "$cfn_deployment_root" || { echo "missing sibling checkout: $cfn_deployment_root" >&2; exit 2; }
demo_compose_dir="$demo_root/compose"
test -f "$demo_compose_dir/compose.yaml" || { echo "missing demo compose: $demo_compose_dir/compose.yaml" >&2; exit 2; }
test -f "$demo_env_file" || { echo "missing demo configuration: copy $demo_root/.env.example to $demo_root/.env" >&2; exit 2; }
test -f "$cfn_deployment_root/.env" || { echo "missing CF configuration: $cfn_deployment_root/.env" >&2; exit 2; }
demo_platform="${DEMO_PLATFORM:-$(awk -F= '$1 == "DEMO_PLATFORM" { print $2; exit }' "$demo_env_file")}"
{
  # Read only this literal setting; never source or evaluate the dotenv file.
  configured_noa_source="$(python3 - "$demo_env_file" <<'PY'
import shlex
import sys
value = ""
with open(sys.argv[1]) as source:
    for line in source:
        if line.lstrip().startswith(("NOA_SAMPLE_SOURCE=", "export NOA_SAMPLE_SOURCE=")):
            tokens = shlex.split(line, comments=True)
            if tokens and tokens[0] == "export":
                tokens = tokens[1:]
            if len(tokens) != 1:
                sys.exit("Invalid NOA_SAMPLE_SOURCE: quote paths containing spaces")
            value = tokens[0].split("=", 1)[1]
print(value)
PY
  )"
  export NOA_SAMPLE_SOURCE="${NOA_SAMPLE_SOURCE:-${configured_noa_source:-$repo_root/../oxp-sample-apps/noa-trip-planner-a2a}}"
}

# The bootstrap container is still part of the Compose dependency graph (the adapters wait for it),
# so with bootstrap=no it runs in skip mode and exits without touching the management plane.
bootstrap_skip=0
if [ "$demo_bootstrap" = no ] || [ "$action" = register-ce ] || [ "$action" = attach ]; then bootstrap_skip=1; fi
state_volume="${DEMO_STATE_VOLUME:-ioc-scale-demo-$demo-state}"
mgmt_url="${DEMO_MGMT_URL:-http://localhost:9000}"

compose() {
  local selected="${COMPOSE_ADAPTER:-$adapter}"
  local container_prefix=ioc-scale-demo-noa
  local config_root="$demo_root/config"
  local project_root="$cfn_deployment_root"
  local files=(-f "$cfn_deployment_root/docker-compose.yml" -f "$repo_root/demos/shared/compose/compose.yaml")
  # Realtime events (event exporter and collector configuration) are common to both adapters.
  files+=(-f "$demo_compose_dir/compose.yaml")
  if [ "$selected" = shadi ]; then
    files+=(-f "$repo_root/demos/shared/compose/compose.shadi.yaml" -f "$demo_compose_dir/compose.shadi.yaml")
  else files+=(-f "$demo_compose_dir/compose.envoy.yaml"); fi
  if [ -n "${DEMO_COMPOSE_OVERRIDE:-}" ]; then
    files+=(-f "$DEMO_COMPOSE_OVERRIDE")
  fi
  # DOCKER_DEFAULT_PLATFORM comes from the CF .env and selects the platform of the CF images
  # (their Compose reads it). Every demo service sets platform: ${DEMO_PLATFORM} explicitly,
  # so the CF value never reaches a demo image.
  local compose_environment=(COMPOSE_PROFILES=)
  # Compose rejects a build whose DOCKER_DEFAULT_PLATFORM is outside the service's platform, so
  # builds run for the demo platform; the CF value is only needed by the other commands.
  if [ "${1:-}" = build ]; then compose_environment+=("DOCKER_DEFAULT_PLATFORM=$demo_platform"); fi
  NOA_DEMO_ROOT="$demo_root" NOA_SAMPLE_SOURCE="${NOA_SAMPLE_SOURCE:-$repo_root/../oxp-sample-apps/noa-trip-planner-a2a}" \
    DEMO_BOOTSTRAP_CONFIG_FILE="${DEMO_BOOTSTRAP_CONFIG_FILE:-$config_root/bootstrap.json}" DEMO_POLICY_CONFIG="${DEMO_POLICY_CONFIG:-$config_root/fake-ce/policy.json}" \
    DEMO_STATE_VOLUME="$state_volume" DEMO_BOOTSTRAP_SKIP="$bootstrap_skip" DEMO_ADAPTER="$selected" DEMO_SCENARIO="$demo" DEMO_CONTAINER_PREFIX="$container_prefix" DEMO_PROXY_ROOT="$repo_root" DEMO_ROOT="$demo_root" DEMO_PLATFORM="$demo_platform" \
    env "${compose_environment[@]}" docker compose --env-file "$cfn_deployment_root/.env" --env-file "$demo_env_file" --project-directory "$project_root" \
      "${files[@]}" "$@"
}

preflight() {
  command -v docker >/dev/null || { echo "Install Docker with the Compose plugin" >&2; return 2; }
  command -v python3 >/dev/null || { echo "Install Python 3 for demo verification" >&2; return 2; }
  COMPOSE_PROFILES= docker compose version >/dev/null
  docker info >/dev/null
  # Validate interpolated configuration without printing credentials to the terminal.
  compose config --quiet
  # The CF Compose hands these .env values to oxp-api; a wrong one only shows up at the first decision.
  compose config --format json | python3 -c '
import json, sys
try:
    env = json.load(sys.stdin)["services"]["oxp-api"]["environment"]
except Exception:
    sys.exit(0)  # nothing to check against
expected = {"POSTGRES_HOST": "ioc-scale-db", "POSTGRES_PORT": "5432", "CLICKHOUSE_DATABASE": "default", "CACHE_ENABLED": "false"}
wrong = {k: env.get(k) for k, v in expected.items() if env.get(k) != v}
if wrong:
    sys.exit("CF .env gives oxp-api %s; set IOC_SCALE_DB=ioc-scale-db, IOC_SCALE_DB_PORT=5432, CLICKHOUSE_DATABASE=default and CACHE_ENABLED=false" % wrong)
' || return 2
  test -f "${NOA_SAMPLE_SOURCE:-$repo_root/../oxp-sample-apps/noa-trip-planner-a2a}/Dockerfile" || { echo "Missing upstream NOA checkout" >&2; return 2; }
}

build_preflight() {
  test -n "${GITHUB_TOKEN:-}" || { echo "export GITHUB_TOKEN with read access to the private CF module (or use build=false with existing images)" >&2; return 2; }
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
  test -n "${GITHUB_TOKEN:-}" || { echo "export GITHUB_TOKEN with read access to the private CF module" >&2; exit 2; }
  if [ "$adapter" = shadi ]; then
    build_image --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-shadi-verifier:dev -f "$repo_root/deployments/docker/Dockerfile.ioc-shadi-verifier" "$repo_root"
    build_image -t ioc-demo-shadi-host:dev -f "$repo_root/demos/shared/shadi-host/Dockerfile" "$repo_root"
  else
    build_image -t ioc-demo-envoy-setup:dev "$repo_root/demos/shared/envoy"
    build_image --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-sidecar:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" "$repo_root"
    build_image -t ioc-enforcement-traceparent:dev -f "$repo_root/deployments/docker/Dockerfile.traceparent-wasm" "$repo_root"
  fi
  build_image --secret id=github_token,env=GITHUB_TOKEN -t ioc-scaling-enforcement-mediation:dev -f "$repo_root/deployments/docker/Dockerfile.ioc-mediation-core" "$repo_root"
  build_image -t ioc-enforcement-proxy-ui:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-frontend" "$repo_root/frontend"
  build_image -t ioc-demo-bootstrap:dev -f "$repo_root/demos/shared/bootstrap/Dockerfile" "$repo_root/demos/shared"
  build_image --secret id=github_token,env=GITHUB_TOKEN -t ioc-demo-fake-ce:dev -f "$repo_root/demos/shared/fake-ce/Dockerfile" "$repo_root/demos/shared"
}

build_demo_runtime() {
  compose build noa demo-noa-ui
  # Not published to a registry: built from source with the same token as the CF module.
  docker build --secret id=GIT_AUTH_TOKEN,env=GITHUB_TOKEN -t ioc-demo-event-exporter:dev "$event_exporter_source"
}

ensure_noa_otel_logs_schema() {
  compose exec -T clickhouse-server sh -ec '
    clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --multiquery
  ' < "$demo_root/config/otel-logs-compat.sql"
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

# The MAS ID the bootstrap writes to the state volume. With bootstrap=no the launcher clears a stale
# one (up) and writes the chosen one (attach); a throwaway container is the only thing that mounts it.
mas_state() {
  compose up --no-start --no-build --no-deps --no-recreate demo-bootstrap >/dev/null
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
  changed="$(python3 - "$mgmt_url" "$demo_root/config/bootstrap.json" "${CFN_NAME:-}" <<'PY'
import json, sys, time, urllib.request
base, config, cfn_name = sys.argv[1].rstrip("/"), sys.argv[2], sys.argv[3]
workspace_name = json.load(open(config))["workspace_name"]
def call(path, method="GET", body=None):
    request = urllib.request.Request(base + path, method=method, data=None if body is None else json.dumps(body).encode(),
                                     headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(request, timeout=5) as response:
        return json.load(response)
deadline, error = time.time() + 90, "no online CFN"
while time.time() < deadline:
    try:
        nodes = [n for n in call("/api/cognition-fabric-nodes")["nodes"]
                 if n["status"] == "online" and (not cfn_name or n["name"] == cfn_name)]
        workspace = next((w for w in call("/api/workspaces")["workspaces"] if w["name"] == workspace_name), None)
        if workspace is None:
            error = "workspace %r not found" % workspace_name
        elif len(nodes) == 1:
            if workspace.get("cfn_id") == nodes[0]["id"]:
                print("unchanged")
            else:
                call("/api/workspaces/" + workspace["id"], "PUT", {"cfn_id": nodes[0]["id"]})
                print("bound")
            sys.exit(0)
        else:
            error = "%d online CFNs match %r (set CFN_NAME)" % (len(nodes), cfn_name)
    except OSError as exc:
        error = str(exc)
    time.sleep(2)
sys.exit("Cannot bind the workspace to a CFN: " + error)
PY
  )"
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
    # The MAS and the Fake CE come later, from the CFN UI: stop whatever an earlier run left behind.
    stop_noa_path "$adapter"
    compose rm --stop --force demo-fake-ce demo-bootstrap
    mas_state clear
    # Nothing in the platform depends on the CFN, and the CFN UI needs it online to show it.
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" ioc-scale-cfn-svc oxp-api otel-collector
  else
    # Register the MAS before specialists start governed MCP discovery.
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" demo-fake-ce oxp-api otel-collector noa-mcp
  fi
  # CF's OXP session columns: a one-shot job that waits for the collector's table.
  compose run --rm -T oxp-clickhouse-init
  wait_until "the OXP API" http_ready_from_oxp "http://127.0.0.1:8000/api/v1/sessions/?limit=1"
  ensure_noa_otel_logs_schema
  if [ "$demo_bootstrap" = yes ]; then
    compose up --no-deps --exit-code-from demo-bootstrap demo-bootstrap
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

# The adapter workload. It needs the MAS ID in the state volume: the Envoy preparer and the Fake CE read it.
up_noa_workload() {
  if [ "$adapter" = shadi ]; then
    # Refresh development certs before trusted hosts cache their TLS config.
    compose up --no-deps --exit-code-from demo-credentials demo-credentials
    compose up -d --no-deps --force-recreate enforcement-shadi-verifier
    compose rm --stop --force noa-caller-host noa-planner-host noa-moderator-host noa-schedule-agent-host noa-itinerary-agent-host noa-concierge-agent-host
  else
    # Static files are prepared on disk; an existing process cannot reload
    # listener/route changes merely because Compose reruns the preparer.
    compose rm --stop --force enforcement-envoy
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
    services+=(noa-caller-host noa-planner-host noa-moderator-host noa-schedule-agent-host noa-itinerary-agent-host noa-concierge-agent-host enforcement-shadi-verifier demo-credentials)
  else services+=(enforcement-envoy enforcement-envoy-config enforcement-sidecar-init enforcement-traceparent-init); fi
  existing="$(COMPOSE_ADAPTER="$selected" compose ps --all --services)"
  if [ "$selected" = envoy ] && ! printf '%s\n' "$existing" | grep -Fxq enforcement-envoy; then return 0; fi
  if [ "$selected" = shadi ] && ! printf '%s\n' "$existing" | grep -Fxq enforcement-shadi-verifier; then return 0; fi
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
    echo "Configuration and Docker ready: $demo/$adapter. This does not qualify live enforcement."
    echo "Builds additionally require GITHUB_TOKEN (private CF Go module); build=false reuses existing images."
    ;;
  status) compose ps --all ;;
  logs) compose logs --follow --tail 100 ;;
  build)
    preflight
    build_preflight; build_shared_runtime
    build_demo_runtime
    ;;
  up)
    trap boot_failure ERR
    preflight
    if [ "$demo_build" = true ]; then
      build_preflight; build_shared_runtime
      build_demo_runtime
    fi
    up_noa
    trap - ERR
    ;;
  verify)
    qualification_status=0
    if [ "$adapter" = shadi ]; then
      NOA_ADAPTER=shadi python3 "$demo_root/verification/verify_shadi.py" || qualification_status=$?
      NOA_ADAPTER=shadi python3 "$demo_root/verification/enforcement.py" || qualification_status=$?
    else
      NOA_ADAPTER="$adapter" python3 "$demo_root/verification/verify.py" || qualification_status=$?
      if [ "$adapter" = envoy ]; then
        NOA_ADAPTER=envoy python3 "$demo_root/verification/enforcement.py" || qualification_status=$?
        # MCP and model-request BLOCKs need an Observe SDK that emits their content before the call (agntcy/observe#140)
        # and config/fake-ce/policy.sdk-events.example.json; they do not apply to the shipped policy.
        if [ "${NOA_SDK_EVENTS:-}" = true ]; then
          python3 "$demo_root/verification/sdk_events.py" || qualification_status=$?
        else
          echo "SKIP: MCP and model-request BLOCKs (set NOA_SDK_EVENTS=true with an SDK that emits content before the call and policy.sdk-events.example.json)."
        fi
      fi
    fi
    exit "$qualification_status"
    ;;
  execution-containers)
    if [ "$adapter" = envoy ]; then
      compose ps -q noa noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp
    else
      compose ps -q noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp
    fi
    ;;
  register-ce)
    # bootstrap=no: start the Fake CE now, so it registers itself in the CFN while the audience watches.
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" demo-fake-ce
    echo "Fake CE registered. Associate it with the MAS in the CFN UI, then run action=attach."
    ;;
  attach)
    # bootstrap=no: bind the MAS created in the CFN UI to the proxy and start the workload.
    resolve_mas_id
    stop_noa_path "$adapter"
    mas_state "$resolved_mas_id"
    compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" demo-fake-ce
    reload_cfn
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
    if [ "$adapter" = shadi ]; then
      docker build --target test-shadi --build-context "demo_runtime=$demo_root/runtime" -f "$demo_root/docker/Dockerfile.mas" "${NOA_SAMPLE_SOURCE:-$repo_root/../oxp-sample-apps/noa-trip-planner-a2a}"
    else
      docker build --target test -f "$demo_root/docker/Dockerfile.mas" "${NOA_SAMPLE_SOURCE:-$repo_root/../oxp-sample-apps/noa-trip-planner-a2a}"
    fi
    docker build --target test -t ioc-noa-demo-ui:test "$demo_root/ui"
    ;;
esac
