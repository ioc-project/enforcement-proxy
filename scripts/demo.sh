#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$repo_root/../ioc-scale-cf-deployment}"
cfn_source_root="${DEMO_CFN_SOURCE_ROOT:-$repo_root/../ioc-scale-cfn-svc}"

usage() { echo "usage: $0 {sre|financial|noa} {config|build|up|verify|request|down|execution-containers|cf-stop|cf-start|reset}" >&2; exit 2; }
demo="${1:-}"; action="${2:-}"
adapter="${ADAPTER:-shadi}"
case "$adapter" in shadi|envoy) ;; *) echo "ADAPTER must be shadi or envoy" >&2; exit 2 ;; esac
case "$demo" in sre) demo_root="$repo_root/demos/docker-compose/agentbridge-sre" ;; financial) demo_root="$repo_root/demos/docker-compose/financial-assistant" ;; noa) demo_root="$repo_root/demos/docker-compose/noa-trip-planner" ;; *) usage ;; esac
case "$action" in config|build|up|verify|request|down|execution-containers|cf-stop|cf-start|reset) ;; *) usage ;; esac
demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"

test -d "$cfn_deployment_root" || { echo "missing sibling checkout: $cfn_deployment_root" >&2; exit 2; }
test -d "$cfn_source_root" || { echo "missing sibling checkout: $cfn_source_root" >&2; exit 2; }
test -f "$demo_root/compose.yaml" || { echo "missing demo compose: $demo_root/compose.yaml" >&2; exit 2; }
test -f "$demo_env_file" || { echo "missing demo configuration: copy $demo_root/.env.example to $demo_root/.env" >&2; exit 2; }
test -f "$cfn_deployment_root/.env" || { echo "missing CF configuration: $cfn_deployment_root/.env" >&2; exit 2; }
demo_platform="${DEMO_PLATFORM:-$(awk -F= '$1 == "DEMO_PLATFORM" { print $2; exit }' "$demo_env_file")}"
test -n "$demo_platform" || { echo "missing DEMO_PLATFORM in $demo_env_file" >&2; exit 2; }

compose() {
  local selected="${COMPOSE_ADAPTER:-$adapter}"
  local container_prefix=ioc-scale-demo
  if [ "$demo" = financial ]; then container_prefix=ioc-scale-demo-financial; fi
  local files=(-f "$cfn_deployment_root/docker-compose.yml" -f "$repo_root/demos/shared/compose.yaml")
  if [ "$selected" = shadi ]; then
    files+=(-f "$repo_root/demos/shared/shadi-host/compose.yaml" -f "$demo_root/compose.yaml")
    if [ "$demo" != financial ]; then files+=(-f "$demo_root/compose.shadi.yaml"); fi
  else
    if [ "$demo" != financial ]; then
      files+=(-f "$demo_root/compose.yaml" -f "$repo_root/demos/shared/compose.envoy.yaml")
    fi
    files+=(-f "$demo_root/compose.envoy.yaml")
  fi
  if [ -n "${DEMO_COMPOSE_OVERRIDE:-}" ]; then
    files+=(-f "$DEMO_COMPOSE_OVERRIDE")
  fi
  DEMO_SCENARIO="$demo" DEMO_CONTAINER_PREFIX="$container_prefix" DEMO_PROXY_ROOT="$repo_root" DEMO_ROOT="$demo_root" DEMO_PLATFORM="$demo_platform" \
    COMPOSE_PROFILES= docker compose --env-file "$cfn_deployment_root/.env" --env-file "$demo_env_file" --project-directory "$cfn_deployment_root" \
      "${files[@]}" "$@"
}

qualify_financial() {
  local configured_port
  configured_port="${DEMO_CHAT_PORT:-$(awk -F= '$1 == "DEMO_CHAT_PORT" { print $2; exit }' "$demo_env_file")}"
  DEMO_CLIENT_URL="${DEMO_CLIENT_URL:-http://127.0.0.1:${configured_port:-5173}}" \
    python3 "$repo_root/demos/shared/qualify_sender.py" financial --adapter "$adapter" "$@" \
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

build_shared_runtime() {
  test -n "${GITHUB_TOKEN:-}" || { echo "export GITHUB_TOKEN with read access to the private CF module" >&2; exit 2; }
  docker build --platform "$demo_platform" -t ioc-scale-cfn-svc:demo "$cfn_source_root"
  if [ "$adapter" = shadi ]; then
    docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-shadi-verifier:dev -f "$repo_root/deployments/docker/Dockerfile.ioc-shadi-verifier" "$repo_root"
    docker build --platform "$demo_platform" -t ioc-demo-shadi-host:dev -f "$repo_root/demos/shared/shadi-host/Dockerfile" "$repo_root"
  else
    docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-financial-sidecar:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" "$repo_root"
    docker build --platform "$demo_platform" -t ioc-financial-traceparent:dev -f "$repo_root/deployments/docker/Dockerfile.traceparent-wasm" "$repo_root"
  fi
  if [ "$demo" = sre ]; then
    docker build --platform "$demo_platform" --target sre-agent -t ioc-sre-agent:dev -f "$repo_root/demos/docker-compose/agentbridge-sre/Dockerfile" "$repo_root"
  fi
  docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-proxy-controller:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-runtime-controller" "$repo_root"
  docker build --platform "$demo_platform" -t ioc-enforcement-proxy-ui:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-frontend" "$repo_root/frontend"
  docker build --platform "$demo_platform" -t ioc-scale-cf-deployment-demo-bootstrap -f "$repo_root/demos/shared/bootstrap/Dockerfile" "$repo_root/demos/shared"
  docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-scale-cf-deployment-demo-fake-ce -f "$repo_root/demos/shared/fake-ce/Dockerfile" "$repo_root/demos/shared"
}

build_financial_runtime() {
  if [ "$adapter" = shadi ]; then
    docker build --platform "$demo_platform" -t ioc-financial-a2a-adapter:dev -f "$demo_root/adapter/Dockerfile" "$repo_root"
  else
    docker build --platform "$demo_platform" -t ioc-financial-http-agent:dev -f "$demo_root/app/Dockerfile" "$repo_root"
  fi
  docker build --platform "$demo_platform" -t ioc-financial-chat-ui:dev "$demo_root/app/chat-ui"
}

build_sre_runtime() {
  if [ "$adapter" = shadi ]; then
    docker build --platform "$demo_platform" --target sre-agent-shadi-controller -t ioc-sre-agent-shadi:dev -f "$repo_root/demos/docker-compose/agentbridge-sre/Dockerfile" "$repo_root"
  fi
  docker build --platform "$demo_platform" -t ioc-sre-demo-ui:dev "$demo_root/ui"
}

build_demo_runtime() {
  if [ "$adapter" = envoy ] && [ "$demo" != financial ]; then
    docker build --platform "$demo_platform" -t ioc-financial-http-agent:dev -f "$repo_root/demos/docker-compose/financial-assistant/app/Dockerfile" "$repo_root"
  fi
  case "$demo" in
    sre) build_sre_runtime ;;
    financial) build_financial_runtime ;;
    noa)
      docker build --platform "$demo_platform" -t ioc-noa-agent:dev -f "$demo_root/Dockerfile" "$repo_root"
      docker build --platform "$demo_platform" -t ioc-noa-demo-ui:dev "$demo_root/ui"
      ;;
  esac
}

stop_hosted_path() {
  local selected="$1" service existing
  local services=()
  if [ "$demo" = sre ]; then
    services=(demo-triage-ui demo-triage-api demo-remediation demo-remediation-sandbox)
    if [ "$selected" = shadi ]; then services+=(triage remediation-agent); fi
  else
    services=(demo-noa-ui demo-noa-caller demo-noa-adapter)
    if [ "$selected" = shadi ]; then services+=(noa-caller noa-planner); fi
  fi
  if [ "$selected" = shadi ]; then
    services+=(demo-verifier demo-credentials)
  else
    services+=(demo-envoy demo-config demo-sidecar-init demo-traceparent-init)
  fi
  existing="$(COMPOSE_ADAPTER="$selected" compose ps --all --services)"
  for service in "${services[@]}"; do
    if printf '%s\n' "$existing" | grep -Fxq "$service"; then
      COMPOSE_ADAPTER="$selected" compose rm --stop --force "$service"
    fi
  done
}

restart_adapter() {
  if [ "$adapter" = shadi ]; then compose restart demo-verifier
  elif [ "$demo" = financial ]; then compose restart envoy
  else compose restart demo-envoy
  fi
}

stop_financial_path() {
  # Remove only this project's known Financial path, never shared data or unrelated orphans.
  local selected="$1" service existing
  local services=(demo-chat-ui financial-a2a-adapter loan-advisor credit-bureau-agent fraud-agent)
  if [ "$selected" = shadi ]; then
    services+=(financial-ui demo-verifier demo-credentials)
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
  config) compose config ;;
  build)
    build_shared_runtime
    build_demo_runtime
    ;;
  up)
    build_shared_runtime
    build_demo_runtime
    if [ "$demo" = financial ]; then
      previous=envoy
      if [ "$adapter" = envoy ]; then previous=shadi; fi
      stop_financial_path "$previous"
    else
      previous=envoy
      if [ "$adapter" = envoy ]; then previous=shadi; fi
      stop_hosted_path "$previous"
    fi
    ensure_cfn_audit_database
    # Select required real dependencies; unrelated OXP analysis workers are not
    # needed for publication/read visibility. One-shot setup services exit normally.
    if [ "$demo" = financial ]; then
      compose up -d --no-build --force-recreate demo-chat-ui enforcement-explorer-ui oxp-api otel-collector
    elif [ "$demo" = noa ]; then
      compose up -d --no-build --force-recreate demo-noa-ui enforcement-explorer-ui oxp-api otel-collector
    else
      compose up -d --no-build --force-recreate demo-triage-ui enforcement-explorer-ui oxp-api otel-collector
    fi
    # The CFN snapshots its workspace list at startup. The bootstrap associates
    # the Default Workspace only after the CFN has registered, so reload it once
    # before qualifying sender decisions.
    compose restart ioc-scale-cfn-svc
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    restart_adapter
    compose up -d --wait --no-deps oxp-api
    echo "Demo ready: $demo, ADAPTER=$adapter"
    ;;
  verify)
    compose exec -T enforcement-explorer-ui sh -ec 'wget -qO- http://127.0.0.1/env-config.js | grep -F "http://127.0.0.1:18082"'
    if [ "$demo" = financial ]; then
      if [ "$adapter" = shadi ]; then
        compose exec -T financial-a2a-adapter wget -qO- http://127.0.0.1:8080/healthz
      else
        compose exec -T financial-a2a-adapter python -c "import urllib.request; urllib.request.urlopen('http://localhost:8080/healthz')"
      fi
      qualify_financial
    elif [ "$demo" = noa ]; then
      compose exec -T demo-noa-ui wget -qO- http://127.0.0.1/healthz
      compose exec -T demo-noa-ui wget -qO- http://127.0.0.1/stats
      compose exec -T noa-trip-planner python -c "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8125/health', timeout=3).read().decode())"
      python3 "$repo_root/demos/shared/qualify_sender.py" noa --adapter "$adapter" --containers "$(compose ps -q demo-noa-adapter)"
    else
      python3 "$repo_root/demos/shared/qualify_sender.py" sre --adapter "$adapter" --containers "$(compose ps -q demo-remediation)"
    fi
    ;;
  request)
    [ "$demo" = financial ] || usage
    qualify_financial --scenario allow
    ;;
  execution-containers)
    if [ "$demo" = financial ]; then
      compose ps -q loan-advisor credit-bureau-agent fraud-agent
    elif [ "$demo" = noa ]; then
      compose ps -q demo-noa-adapter
    else
      compose ps -q demo-remediation
    fi
    ;;
  cf-stop) compose stop ioc-scale-cfn-svc ;;
  cf-start)
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    # The cached gRPC channel may remain in reconnect backoff after CFN restarts.
    # Restart the adapter so the next demo beat dials the healthy CFN immediately.
    restart_adapter
    ;;
  reset) compose exec -T postgres psql -U postgres -d ioc_enforcement_proxy -c 'TRUNCATE TABLE audit_records' ;;
  down)
    if [ "$demo" = financial ]; then
      stop_financial_path shadi
      stop_financial_path envoy
    else
      stop_hosted_path shadi
      stop_hosted_path envoy
    fi
    compose --profile legacy-ce down
    ;;
esac
