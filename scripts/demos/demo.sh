#!/usr/bin/env bash
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$repo_root/../ioc-scale-cf-deployment}"
# OXP event exporter (cisco-eti/ioc-scaling-oxp, event-exporter) from main, like the OXP API image;
# DEMO_EVENT_EXPORTER_SOURCE may point to a local checkout of that directory instead.
event_exporter_source="${DEMO_EVENT_EXPORTER_SOURCE:-https://github.com/cisco-eti/ioc-scaling-oxp.git#main:event-exporter}"

usage() {
  echo "usage: make demo name=<financial-assistant|noa> adapter=<shadi|envoy> infra=<docker|k8s> action=<action>"
  echo "actions: up (default), doctor, config, images, build, verify, status, logs, down"
  echo "advanced: request (Financial), execution-containers, cf-stop, cf-start, reset"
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
case "$adapter" in shadi|envoy) ;; *) echo "ADAPTER must be shadi or envoy" >&2; exit 2 ;; esac
case "$infra" in docker) ;; k8s) echo "Kubernetes demos are not implemented; see demos/k8s/README.md. No Docker fallback." >&2; exit 2 ;; *) echo "infra must be docker or k8s" >&2; exit 2 ;; esac
case "$demo_build" in true|false) ;; *) echo "build must be true or false" >&2; exit 2 ;; esac
case "$demo" in financial-assistant) demo=financial ;; noa-trip-planner|noa-a2a) echo "Use make demo name=noa adapter=$adapter; the old NOA demos are retired" >&2; exit 2 ;; esac
case "$demo" in financial) demo_root="$repo_root/demos/docker-compose/financial-assistant" ;; noa) demo_root="$repo_root/demos/docker-compose/noa" ;; *) usage >&2; exit 2 ;; esac
case "$action" in config|images|build|up|verify|request|down|execution-containers|cf-stop|cf-start|reset|doctor|status|logs|test) ;; *) usage >&2; exit 2 ;; esac
if [ "$action" = test ] && [ "$demo" != noa ]; then echo "action=test is only supported by NOA" >&2; exit 2; fi
if [ "$action" = request ] && [ "$demo" != financial ]; then echo "request is only supported by financial-assistant" >&2; exit 2; fi

demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"

test -d "$cfn_deployment_root" || { echo "missing sibling checkout: $cfn_deployment_root" >&2; exit 2; }
demo_compose_dir="$demo_root"
if [ "$demo" = noa ]; then demo_compose_dir="$demo_root/compose"; fi
test -f "$demo_compose_dir/compose.yaml" || { echo "missing demo compose: $demo_compose_dir/compose.yaml" >&2; exit 2; }
test -f "$demo_env_file" || { echo "missing demo configuration: copy $demo_root/.env.example to $demo_root/.env" >&2; exit 2; }
test -f "$cfn_deployment_root/.env" || { echo "missing CF configuration: $cfn_deployment_root/.env" >&2; exit 2; }
demo_platform="${DEMO_PLATFORM:-$(awk -F= '$1 == "DEMO_PLATFORM" { print $2; exit }' "$demo_env_file")}"
if [ "$demo" != noa ]; then
  test -n "$demo_platform" || { echo "missing DEMO_PLATFORM in $demo_env_file" >&2; exit 2; }
fi
if [ "$demo" = noa ]; then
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
fi

compose() {
  local selected="${COMPOSE_ADAPTER:-$adapter}"
  local container_prefix=ioc-scale-demo
  if [ "$demo" = financial ]; then container_prefix=ioc-scale-demo-financial; fi
  local config_root="$demo_root"
  local project_root="$cfn_deployment_root"
  if [ "$demo" = noa ]; then config_root="$demo_root/config"; container_prefix=ioc-scale-demo-noa; fi
  local files=(-f "$cfn_deployment_root/docker-compose.yml" -f "$repo_root/demos/shared/compose/compose.yaml")
  if [ "$demo" = noa ]; then
    # Realtime events (event exporter and collector configuration) are common to both adapters.
    files+=(-f "$demo_compose_dir/compose.yaml")
    if [ "$selected" = shadi ]; then
      files+=(-f "$repo_root/demos/shared/compose/compose.shadi.yaml" -f "$demo_compose_dir/compose.shadi.yaml")
    else files+=(-f "$demo_compose_dir/compose.envoy.yaml"); fi
  elif [ "$selected" = shadi ]; then
    files+=(-f "$repo_root/demos/shared/compose/compose.shadi.yaml" -f "$demo_root/compose.yaml")
  else
    files+=(-f "$demo_root/compose.envoy.yaml")
  fi
  if [ -n "${DEMO_COMPOSE_OVERRIDE:-}" ]; then
    files+=(-f "$DEMO_COMPOSE_OVERRIDE")
  fi
  # Empty, not unset: Compose also reads DOCKER_DEFAULT_PLATFORM from the CF .env and
  # would apply it to every demo service that has no explicit platform.
  local compose_environment=(COMPOSE_PROFILES= DOCKER_DEFAULT_PLATFORM=)
  NOA_DEMO_ROOT="$demo_root" NOA_SAMPLE_SOURCE="${NOA_SAMPLE_SOURCE:-$repo_root/../oxp-sample-apps/noa-trip-planner-a2a}" \
    DEMO_BOOTSTRAP_CONFIG_FILE="${DEMO_BOOTSTRAP_CONFIG_FILE:-$config_root/bootstrap.json}" DEMO_POLICY_CONFIG="${DEMO_POLICY_CONFIG:-$config_root/fake-ce/policy.json}" \
    DEMO_STATE_VOLUME="${DEMO_STATE_VOLUME:-ioc-scale-demo-$demo-state}" DEMO_ADAPTER="$selected" DEMO_SCENARIO="$demo" DEMO_CONTAINER_PREFIX="$container_prefix" DEMO_PROXY_ROOT="$repo_root" DEMO_ROOT="$demo_root" DEMO_PLATFORM="$demo_platform" \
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
expected = {"POSTGRES_HOST": "ioc-scale-db", "POSTGRES_PORT": "5432", "CLICKHOUSE_DATABASE": "default"}
wrong = {k: env.get(k) for k, v in expected.items() if env.get(k) != v}
if wrong:
    sys.exit("CF .env gives oxp-api %s; set IOC_SCALE_DB=ioc-scale-db, IOC_SCALE_DB_PORT=5432 and CLICKHOUSE_DATABASE=default" % wrong)
' || return 2
  if [ "$demo" = noa ]; then
    test -f "${NOA_SAMPLE_SOURCE:-$repo_root/../oxp-sample-apps/noa-trip-planner-a2a}/Dockerfile" || { echo "Missing upstream NOA checkout" >&2; return 2; }
  fi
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

qualify_financial() {
  local configured_port
  configured_port="${DEMO_CHAT_PORT:-$(awk -F= '$1 == "DEMO_CHAT_PORT" { print $2; exit }' "$demo_env_file")}"
  DEMO_CLIENT_URL="${DEMO_CLIENT_URL:-http://127.0.0.1:${configured_port:-5173}}" \
    python3 "$repo_root/demos/shared/verification/commands/qualify_sender.py" financial --adapter "$adapter" "$@" \
      --containers "$(compose ps -q loan-advisor credit-bureau-agent fraud-agent)"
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
  if [ "$demo" = noa ]; then
    docker build "$@"
  else
    docker build --platform "$demo_platform" "$@"
  fi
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

build_financial_runtime() {
  if [ "$adapter" = shadi ]; then
    docker build --platform "$demo_platform" -t ioc-financial-a2a-adapter:dev -f "$demo_root/adapter/Dockerfile" "$repo_root"
  else
    docker build --platform "$demo_platform" -t ioc-financial-http-agent:dev -f "$demo_root/app/Dockerfile" "$repo_root"
  fi
  docker build --platform "$demo_platform" -t ioc-financial-chat-ui:dev "$demo_root/app/chat-ui"
}

build_demo_runtime() {
  case "$demo" in
    financial) build_financial_runtime ;;
    noa)
      compose build noa demo-noa-ui
      # Not published to a registry: built from source with the same token as the CF module.
      docker build --secret id=GIT_AUTH_TOKEN,env=GITHUB_TOKEN -t ioc-demo-event-exporter:dev "$event_exporter_source" ;;
  esac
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

up_noa() {
  # Switching adapters removes only the previous NOA transport/workload path.
  # Shared CF/OXP services, audit data and named volumes are retained.
  local previous
  for previous in envoy shadi; do
    if [ "$previous" != "$adapter" ]; then stop_noa_path "$previous"; fi
  done
  ensure_cfn_audit_database
  # Register the MAS before specialists start governed MCP discovery.
  compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" demo-fake-ce oxp-api otel-collector noa-mcp
  # CF's OXP session columns: a one-shot job that waits for the collector's table.
  compose run --rm -T oxp-clickhouse-init
  wait_until "the OXP API" http_ready_from_oxp "http://127.0.0.1:8000/api/v1/sessions/?limit=1"
  ensure_noa_otel_logs_schema
  compose up --no-deps --exit-code-from demo-bootstrap demo-bootstrap
  # The CFN reads its workspace only at startup, and the bootstrap associates the workspace
  # after the CFN has registered, so reload it once before any decision is requested.
  compose restart ioc-scale-cfn-svc
  compose up -d --wait --no-deps ioc-scale-cfn-svc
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
  # The sidecar and the verifier queue audit records to this service, so it must answer first.
  compose up -d --no-build --no-deps --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" enforcement-postgres
  compose up -d --no-build --no-deps enforcement-mediation-core
  wait_until "the audit service" http_ready_from_oxp "http://enforcement-mediation-core:8082/v1/audit-records?page_size=1"
  compose up -d --no-build --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" demo-noa-ui enforcement-explorer-ui
  if [ "$adapter" = envoy ]; then
    echo "NOA ready ($adapter). UI: http://localhost:18090 | MAS API: internal; Envoy mediates MAS calls"
  else
    echo "NOA ready ($adapter). UI: http://localhost:18090 | API: http://localhost:18095"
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

stop_sre_path() {
  local selected="$1" service existing
  local services=(demo-triage-ui demo-triage-api demo-remediation demo-remediation-sandbox)
  if [ "$selected" = shadi ]; then
    services+=(triage remediation-agent enforcement-shadi-verifier demo-credentials)
  else
    services+=(enforcement-envoy enforcement-envoy-config enforcement-sidecar-init enforcement-traceparent-init)
  fi
  existing="$(COMPOSE_ADAPTER="$selected" compose ps --all --services)"
  for service in "${services[@]}"; do
    if printf '%s\n' "$existing" | grep -Fxq "$service"; then
      COMPOSE_ADAPTER="$selected" compose rm --stop --force "$service"
    fi
  done
}

restart_adapter() {
  if [ "$adapter" = shadi ]; then compose restart enforcement-shadi-verifier
  elif [ "$demo" = financial ]; then compose restart envoy
  else compose restart enforcement-envoy
  fi
}

stop_financial_path() {
  # Remove only this project's known Financial path, never shared data or unrelated orphans.
  local selected="$1" service existing
  local services=(demo-chat-ui financial-a2a-adapter loan-advisor credit-bureau-agent fraud-agent)
  if [ "$selected" = shadi ]; then
    services+=(financial-ui enforcement-shadi-verifier demo-credentials)
  else
    services+=(envoy sidecar-init traceparent-init envoy-credentials)
  fi
  existing="$(COMPOSE_ADAPTER="$selected" compose ps --all --services)"
  for service in "${services[@]}"; do
    if printf '%s\n' "$existing" | grep -Fxq "$service"; then
      COMPOSE_ADAPTER="$selected" compose rm --stop --force "$service"
    fi
  done
}

case "$action" in
  images)
    # Inspect only the dependency closure actually booted by this demo. Never
    # print Compose environments (provider/build credentials may be present).
    case "$demo" in
      noa) roots=demo-noa-ui ;;
      financial) roots=demo-chat-ui ;;
    esac
    roots="$roots,enforcement-explorer-ui"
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
    if [ "$demo" = noa ]; then compose config --quiet; compose config --services
    else compose config; fi ;;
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
    if [ "$demo" = noa ]; then up_noa; trap - ERR; exit 0; fi
    if [ "$demo" = financial ]; then
      previous=envoy
      if [ "$adapter" = envoy ]; then previous=shadi; fi
      stop_financial_path "$previous"
    else
      previous=envoy
      if [ "$adapter" = envoy ]; then previous=shadi; fi
      stop_sre_path "$previous"
    fi
    ensure_cfn_audit_database
    # Select required real dependencies; unrelated OXP analysis workers are not
    # needed for publication/read visibility. One-shot setup services exit normally.
    compose up -d --no-build --force-recreate demo-chat-ui enforcement-explorer-ui oxp-api otel-collector
    # The CFN snapshots its workspace list at startup. The bootstrap associates
    # the Default Workspace only after the CFN has registered, so reload it once
    # before qualifying sender decisions.
    compose restart ioc-scale-cfn-svc
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    restart_adapter
    compose up -d --wait --no-deps oxp-api
    # Wait for all selected long-running endpoints and successful setup jobs.
    case "$demo" in
      financial) ready_service=demo-chat-ui ;;
    esac
    compose up -d --wait --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" --no-build "$ready_service" enforcement-explorer-ui oxp-api otel-collector
    trap - ERR
    echo "Demo ready: $demo, ADAPTER=$adapter"
    if [ "$demo" = financial ]; then
      configured_port="${DEMO_CHAT_PORT:-$(awk -F= '$1 == "DEMO_CHAT_PORT" { print $2; exit }' "$demo_env_file")}"
      echo "Chat: http://localhost:${configured_port:-5173}"
    else
      echo "Demo UI: http://localhost:18090"
    fi
    echo "Explorer: http://localhost:18091 | audit API: http://localhost:18082"
    echo "Next: make demo name=$demo adapter=$adapter action=verify"
    ;;
  verify)
    if [ "$demo" = noa ]; then
      qualification_status=0
      if [ "$adapter" = shadi ]; then
        NOA_ADAPTER=shadi python3 "$demo_root/verification/verify_shadi.py" || qualification_status=$?
        NOA_ADAPTER=shadi python3 "$demo_root/verification/enforcement.py" || qualification_status=$?
      else
        NOA_ADAPTER="$adapter" python3 "$demo_root/verification/verify.py" || qualification_status=$?
      fi
      # Native Envoy and the restored SHADi fixture have separate qualifications.
      exit "$qualification_status"
    fi
    compose exec -T enforcement-explorer-ui sh -ec 'wget -qO- http://127.0.0.1/env-config.js | grep -F "http://127.0.0.1:18082"'
    if [ "$demo" = financial ]; then
      if [ "$adapter" = shadi ]; then
        compose exec -T financial-a2a-adapter wget -qO- http://127.0.0.1:8080/healthz
      else
        compose exec -T financial-a2a-adapter python -c "import urllib.request; urllib.request.urlopen('http://localhost:8080/healthz')"
      fi
      qualify_financial
    fi
    ;;
  request)
    [ "$demo" = financial ] || usage
    qualify_financial --scenario allow
    ;;
  execution-containers)
    if [ "$demo" = noa ]; then
      if [ "$adapter" = envoy ]; then
        compose ps -q noa noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp
      else
        compose ps -q noa-moderator noa-schedule-agent noa-itinerary-agent noa-concierge-agent noa-mcp
      fi
    elif [ "$demo" = financial ]; then
      compose ps -q loan-advisor credit-bureau-agent fraud-agent
    fi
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
    if [ "$demo" = noa ]; then
      stop_noa_path "$adapter"
      exit 0
    elif [ "$demo" = financial ]; then
      stop_financial_path shadi
      stop_financial_path envoy
    else
      stop_sre_path shadi
      stop_sre_path envoy
    fi
    compose --profile legacy-ce down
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
