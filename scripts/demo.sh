#!/usr/bin/env bash
set -euo pipefail

if [ "${1:-}" = financial ]; then
  shift
  exec bash "$(dirname "${BASH_SOURCE[0]}")/demo-financial.sh" "$@"
fi
if [ "${1:-}" = noa-a2a ]; then
  shift
  exec bash "$(dirname "${BASH_SOURCE[0]}")/demo-noa-a2a.sh" "$@"
fi

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export ADAPTER="${ADAPTER:-shadi}"
case "$ADAPTER" in shadi|envoy) ;; *) echo 'ADAPTER must be shadi or envoy' >&2; exit 2 ;; esac
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$repo_root/../ioc-scale-cf-deployment}"
cfn_source_root="${DEMO_CFN_SOURCE_ROOT:-$repo_root/../ioc-scale-cfn-svc}"
export DEMO_CREDENTIALS="${DEMO_CREDENTIALS:-$repo_root/.local/hosted-${1:-demo}-credentials}"

usage() { echo "usage: $0 {sre|financial|noa} {config|build|up|verify|down|cf-stop|cf-start|reset}" >&2; exit 2; }
demo="${1:-}"; action="${2:-}"
case "$demo" in sre) demo_root="$repo_root/demos/docker-compose/agentbridge-sre" ;; noa) demo_root="$repo_root/demos/docker-compose/noa-trip-planner" ;; *) usage ;; esac
case "$action" in config|build|up|backend-up|verify|down|cf-stop|cf-start|reset) ;; *) usage ;; esac
demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"

test -d "$cfn_deployment_root" || { echo "missing sibling checkout: $cfn_deployment_root" >&2; exit 2; }
test -d "$cfn_source_root" || { echo "missing sibling checkout: $cfn_source_root" >&2; exit 2; }
test -f "$demo_root/compose.yaml" || { echo "missing demo compose: $demo_root/compose.yaml" >&2; exit 2; }
test -f "$demo_env_file" || { echo "missing demo configuration: copy $demo_root/.env.example to $demo_root/.env" >&2; exit 2; }
test -f "$cfn_deployment_root/.env" || { echo "missing CF configuration: $cfn_deployment_root/.env" >&2; exit 2; }
demo_platform="$(awk -F= '$1 == "DEMO_PLATFORM" { print $2; exit }' "$demo_env_file")"
test -n "$demo_platform" || { echo "missing DEMO_PLATFORM in $demo_env_file" >&2; exit 2; }
adapter_files=()
adapter_service=demo-agentbridge
if [ "$ADAPTER" = envoy ]; then
  adapter_files=(-f "$repo_root/demos/shared/compose.envoy.yaml")
  adapter_service=demo-envoy
fi
adapter_files+=(-f "$demo_root/compose.$ADAPTER.yaml")

compose() {
  DEMO_PROXY_ROOT="$repo_root" DEMO_ROOT="$demo_root" \
    COMPOSE_PROFILES= docker compose --env-file "$cfn_deployment_root/.env" --env-file "$demo_env_file" --project-directory "$cfn_deployment_root" \
      -f "$cfn_deployment_root/docker-compose.yml" -f "$demo_root/compose.yaml" "${adapter_files[@]}" "$@"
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
  docker build --platform "$demo_platform" --build-context "shared=$repo_root/demos/shared" -t ioc-financial-http-agent:dev "$repo_root/demos/docker-compose/financial-assistant/app"
  if [ "$ADAPTER" = shadi ]; then
    docker build --platform "$demo_platform" --build-context "shadi=${SHADI_REPO:-https://github.com/agntcy/shadi.git#ae3be834c8203e339403c2600cd082d3d0f62a3d}" -t ioc-demo-shadi-host:dev -t ioc-financial-shadi-host:dev -f "$repo_root/demos/shared/shadi-host/Dockerfile" "$repo_root"
    docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-shadi-hooks:dev -f "$repo_root/deployments/docker/Dockerfile.ioc-shadi-hooks" "$repo_root"
  else
    docker build --platform "$demo_platform" -t ioc-demo-http-host:dev -f "$repo_root/demos/shared/Dockerfile.http-host" "$repo_root"
    docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-financial-sidecar:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" "$repo_root"
    docker build --platform "$demo_platform" -t ioc-financial-traceparent:dev -f "$repo_root/deployments/docker/Dockerfile.traceparent-wasm" "$repo_root"
  fi
  docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-proxy-controller:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-runtime-controller" "$repo_root"
  docker build --platform "$demo_platform" -t ioc-enforcement-proxy-ui:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-frontend" "$repo_root/frontend"
  docker build --platform "$demo_platform" -t ioc-scale-cf-deployment-demo-bootstrap -f "$repo_root/demos/shared/bootstrap/Dockerfile" "$repo_root/demos/shared"
  docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-scale-cf-deployment-demo-fake-ce -f "$repo_root/demos/shared/fake-ce/Dockerfile" "$repo_root/demos/shared"
}

build_demo_runtime() {
  case "$demo" in
    sre) docker build --platform "$demo_platform" -t ioc-sre-demo-ui:dev "$demo_root/ui" ;;
    noa) docker build --platform "$demo_platform" -t ioc-noa-demo-ui:dev "$demo_root/ui" ;;
  esac
}

case "$action" in
  config) compose config --quiet; compose config --services ;;
  build)
    build_shared_runtime
    build_demo_runtime
    ;;
  up|backend-up)
    if [ "${DEMO_SKIP_BUILD:-false}" != true ]; then
      build_shared_runtime
      build_demo_runtime
    fi
    mkdir -p "$DEMO_CREDENTIALS"
    chmod 700 "$DEMO_CREDENTIALS"
    ensure_cfn_audit_database
    compose up -d --no-build oxp-api otel-collector
    compose up -d --no-deps --wait oxp-api otel-collector
    compose run --rm oxp-clickhouse-init
    compose up -d --no-build --wait ioc-scale-cfn-svc postgres controller demo-fake-ce
    compose run --rm --no-deps demo-bootstrap
    compose restart ioc-scale-cfn-svc
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    if [ "$action" = backend-up ]; then exit 0; fi
    if [ "$demo" = noa ]; then
      compose stop demo-noa-caller demo-noa-adapter demo-noa-ui 2>/dev/null || true
    else
      compose stop demo-triage-api demo-remediation demo-remediation-sandbox demo-triage-ui 2>/dev/null || true
    fi
    compose run --rm --no-deps demo-config
    # Fixed names are shared between flavours; remove only stale Compose orphans,
    # never volumes. Stop old workloads before changing credentials/transport.
    if [ "$ADAPTER" = envoy ]; then
      compose run --rm --no-deps demo-sidecar-init
      compose run --rm --no-deps demo-traceparent-init
    fi
    compose up -d --no-deps --remove-orphans --force-recreate "$adapter_service"
    if [ "$demo" = noa ]; then
      compose up -d --no-build --wait noa-trip-planner
      compose up -d --no-deps --force-recreate --wait demo-noa-adapter demo-noa-caller
      compose up -d --no-deps --force-recreate demo-noa-ui enforcement-explorer-ui
    else
      compose up -d --no-deps --force-recreate --wait demo-remediation demo-triage-api demo-remediation-sandbox
      compose up -d --no-deps --force-recreate demo-triage-ui enforcement-explorer-ui
    fi
    ;;
  verify)
    compose exec -T enforcement-explorer-ui sh -ec 'wget -qO- http://127.0.0.1/env-config.js | grep -F "http://127.0.0.1:18082"'
    if [ "$demo" = noa ]; then
      compose exec -T demo-noa-ui wget -qO- http://127.0.0.1/healthz
      compose exec -T demo-noa-ui wget -qO- http://127.0.0.1/stats
      compose exec -T noa-trip-planner python -c "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8125/health', timeout=3).read().decode())"
    else
      compose ps --status running
    fi
    python3 "$demo_root/verify.py"
    ;;
  cf-stop) compose stop ioc-scale-cfn-svc ;;
  cf-start)
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    # The cached gRPC channel may remain in reconnect backoff after CFN restarts.
    # Restart AgentBridge so the next demo beat dials the healthy CFN immediately.
    compose restart "$adapter_service"
    ;;
  reset) compose exec -T postgres psql -U postgres -d ioc_enforcement_proxy -c 'TRUNCATE TABLE audit_records' ;;
  down) compose down --remove-orphans ;;
esac
