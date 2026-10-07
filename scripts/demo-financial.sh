#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export DEMO_ROOT="$root/demos/docker-compose/financial-assistant"
export ADAPTER="${ADAPTER:-shadi}"
case "$ADAPTER" in shadi|envoy) ;; *) echo 'ADAPTER must be shadi or envoy' >&2; exit 2 ;; esac
action="${1:-}"
case "$action" in config|build|up|request|verify|down|compose) ;; *) echo 'expected config|build|up|request|verify|down' >&2; exit 2 ;; esac
cf_deploy="${DEMO_CFN_DEPLOYMENT_ROOT:-$root/../ioc-scale-cf-deployment}"
cf_source="${DEMO_CFN_SOURCE_ROOT:-$root/../ioc-scale-cfn-svc}"
env_file="${DEMO_ENV_FILE:-$DEMO_ROOT/.env}"
test -f "$env_file" || { echo "Create $env_file from .env.example" >&2; exit 2; }
test -f "$cf_deploy/docker-compose.yml" && test -f "$cf_deploy/.env" || { echo "Configure the existing CF deployment at $cf_deploy" >&2; exit 2; }
export DEMO_CREDENTIALS="${DEMO_CREDENTIALS:-$root/.local/financial-credentials}"
export DEMO_WORKER_IMAGE=ioc-financial-http-agent:dev
if [ "$ADAPTER" = shadi ]; then export DEMO_WORKER_IMAGE=ioc-financial-shadi-host:dev; fi
export COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-ioc-financial-enforcement}"
compose() {
  COMPOSE_PROFILES= docker compose --env-file "$cf_deploy/.env" --env-file "$env_file" \
    --project-directory "$cf_deploy" -f "$cf_deploy/docker-compose.yml" \
    -f "$DEMO_ROOT/compose.yaml" -f "$DEMO_ROOT/compose.$ADAPTER.yaml" "$@"
}
build() {
  test -n "${GITHUB_TOKEN:-}" || { echo 'Export GITHUB_TOKEN for the private CF module' >&2; exit 2; }
  test -f "$cf_source/Dockerfile" || { echo "Missing CFN source: $cf_source" >&2; exit 2; }
  # Let Compose resolve shell/.env precedence without sourcing secret-bearing files.
  export DOCKER_DEFAULT_PLATFORM
  DOCKER_DEFAULT_PLATFORM="$(compose config --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["ioc-scale-cfn-svc"]["platform"])')"
  docker build -t ioc-scale-cfn-svc:demo "$cf_source"
  docker build --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-proxy-controller:dev -f "$root/deployments/docker/Dockerfile.enforcement-proxy-runtime-controller" "$root"
  docker build --secret id=github_token,env=GITHUB_TOKEN -t ioc-financial-fake-ce:dev -f "$root/demos/shared/fake-ce/Dockerfile" "$root/demos/shared"
  docker build -t ioc-financial-bootstrap:dev -f "$root/demos/shared/bootstrap/Dockerfile" "$root/demos/shared"
  docker build --build-context "shared=$root/demos/shared" -t ioc-financial-http-agent:dev "$DEMO_ROOT/app"
  docker build -t ioc-financial-chat-ui:dev "$DEMO_ROOT/app/chat-ui"
  docker build -t ioc-enforcement-proxy-ui:dev -f "$root/deployments/docker/Dockerfile.enforcement-proxy-frontend" "$root/frontend"
  if [ "$ADAPTER" = shadi ]; then
    context="${SHADI_REPO:-https://github.com/agntcy/shadi.git#ae3be834c8203e339403c2600cd082d3d0f62a3d}"
    case "$context" in https://*|git://*) ;; *) context="$(cd "$context" && pwd)" ;; esac
    docker build --build-context "shadi=$context" -t ioc-demo-shadi-host:dev -t ioc-financial-shadi-host:dev -f "$root/demos/shared/shadi-host/Dockerfile" "$root"
    docker build --secret id=github_token,env=GITHUB_TOKEN -t ioc-shadi-hooks:dev -f "$root/deployments/docker/Dockerfile.ioc-shadi-hooks" "$root"
  else
    docker build --secret id=github_token,env=GITHUB_TOKEN -t ioc-financial-sidecar:dev -f "$root/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" "$root"
    docker build -t ioc-financial-traceparent:dev -f "$root/deployments/docker/Dockerfile.traceparent-wasm" "$root"
  fi
}
ensure_cfn_audit_database() {
  compose up -d --wait ioc-scale-db
  compose exec -T ioc-scale-db sh -ec '
    if ! psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT 1 FROM pg_database WHERE datname = '\''cfn_audit'\''" | grep -q 1; then
      psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "CREATE DATABASE cfn_audit"
    fi
  '
}
case "$action" in
  config) compose config --quiet; compose config --services ;;
  build) build ;;
  up)
    if [ "${DEMO_SKIP_BUILD:-false}" != true ]; then build; fi
    mkdir -p "$DEMO_CREDENTIALS"
    chmod 700 "$DEMO_CREDENTIALS"
    ensure_cfn_audit_database
    # Proposed activities need OXP before either gate; don't assume another demo
    # has started its collector. Start one-shot dependencies without --wait,
    # then wait only for the long-running endpoints.
    compose up -d --no-build oxp-api otel-collector
    compose up -d --no-deps --wait oxp-api otel-collector
    # The collector creates otel_traces, but the API also needs the deployment's
    # materialized session/application/agent columns on a fresh volume.
    compose run --rm oxp-clickhouse-init
    # Shared data survives mode changes. Stop only this demo's previous workload path.
    compose stop financial-a2a-adapter loan-advisor credit-bureau-agent fraud-agent demo-chat-ui 2>/dev/null || true
    compose up -d --no-build --wait ioc-scale-cfn-svc postgres controller demo-fake-ce
    compose run --rm --no-deps demo-bootstrap
    compose restart ioc-scale-cfn-svc
    compose up -d --no-deps --wait ioc-scale-cfn-svc
    compose run --rm --no-deps demo-config
    if [ "$ADAPTER" = shadi ]; then
      compose up -d --no-deps --remove-orphans --force-recreate shadi-hooks
    else
      compose run --rm --no-deps sidecar-init
      compose run --rm --no-deps traceparent-init
      compose up -d --no-deps --remove-orphans --force-recreate envoy
    fi
    compose up -d --no-deps --force-recreate --wait credit-bureau-mcp loan-advisor credit-bureau-agent fraud-agent
    compose up -d --no-deps --force-recreate financial-a2a-adapter demo-chat-ui enforcement-explorer-ui
    compose up -d --no-deps --wait financial-a2a-adapter
    echo "Financial demo ready: ADAPTER=$ADAPTER (see configured chat/audit ports in .env)"
    ;;
  request|verify) python3 "$DEMO_ROOT/validate.py" "$action" ;;
  down) compose down --remove-orphans ;;
  compose) shift; compose "$@" ;;
esac
