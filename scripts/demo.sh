#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cfn_deployment_root="${DEMO_CFN_DEPLOYMENT_ROOT:-$repo_root/../ioc-scale-cf-deployment}"
cfn_source_root="${DEMO_CFN_SOURCE_ROOT:-$repo_root/../ioc-scale-cfn-svc}"
slim_root="${DEMO_SLIM_ROOT:-$repo_root/../ioc-scaling-enforcement-proxy-slimshadi}"

usage() { echo "usage: $0 {sre|financial|noa} {config|build|up|verify|down|cf-stop|cf-start|reset}" >&2; exit 2; }
demo="${1:-}"; action="${2:-}"
case "$demo" in sre) demo_root="$repo_root/demos/docker-compose/agentbridge-sre" ;; financial) demo_root="$repo_root/demos/docker-compose/financial-assistant" ;; noa) demo_root="$repo_root/demos/docker-compose/noa-trip-planner" ;; *) usage ;; esac
case "$action" in config|build|up|verify|down) ;; cf-stop|cf-start|reset) [ "$demo" != financial ] || usage ;; *) usage ;; esac
demo_env_file="${DEMO_ENV_FILE:-$demo_root/.env}"

test -d "$cfn_deployment_root" || { echo "missing sibling checkout: $cfn_deployment_root" >&2; exit 2; }
test -d "$cfn_source_root" || { echo "missing sibling checkout: $cfn_source_root" >&2; exit 2; }
if [ "$demo" != noa ]; then
  test -d "$slim_root" || { echo "missing sibling checkout: $slim_root" >&2; exit 2; }
fi
test -f "$demo_root/compose.yaml" || { echo "missing demo compose: $demo_root/compose.yaml" >&2; exit 2; }
test -f "$demo_env_file" || { echo "missing demo configuration: copy $demo_root/.env.example to $demo_root/.env" >&2; exit 2; }
test -f "$cfn_deployment_root/.env" || { echo "missing CF configuration: $cfn_deployment_root/.env" >&2; exit 2; }
demo_platform="$(awk -F= '$1 == "DEMO_PLATFORM" { print $2; exit }' "$demo_env_file")"
test -n "$demo_platform" || { echo "missing DEMO_PLATFORM in $demo_env_file" >&2; exit 2; }

compose() {
  DEMO_PROXY_ROOT="$repo_root" DEMO_ROOT="$demo_root" DEMO_SLIM_ROOT="$slim_root" \
    COMPOSE_PROFILES= docker compose --env-file "$cfn_deployment_root/.env" --env-file "$demo_env_file" --project-directory "$cfn_deployment_root" \
      -f "$cfn_deployment_root/docker-compose.yml" -f "$demo_root/compose.yaml" "$@"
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
  docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-proxy-agentbridge:dev -f "$repo_root/deployments/docker/Dockerfile.ioc-agentbridge" "$repo_root"
  if [ "$demo" != noa ]; then
    docker build --platform "$demo_platform" --target sre-agent -t ioc-sre-agent:dev -f "$repo_root/demos/docker-compose/agentbridge-sre/Dockerfile" "$repo_root"
  fi
  docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-enforcement-proxy-controller:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-runtime-controller" "$repo_root"
  docker build --platform "$demo_platform" -t ioc-enforcement-proxy-ui:dev -f "$repo_root/deployments/docker/Dockerfile.enforcement-proxy-frontend" "$repo_root/frontend"
  docker build --platform "$demo_platform" -t ioc-scale-cf-deployment-demo-bootstrap -f "$repo_root/demos/shared/bootstrap/Dockerfile" "$repo_root/demos/shared"
  docker build --platform "$demo_platform" --secret id=github_token,env=GITHUB_TOKEN -t ioc-scale-cf-deployment-demo-fake-ce -f "$repo_root/demos/shared/fake-ce/Dockerfile" "$repo_root/demos/shared"
}

build_financial_runtime() {
  docker build --platform "$demo_platform" --target worker-runtime -t ioc-slim-shadi-worker-runtime:dev -f "$slim_root/docker/Dockerfile" "$slim_root"
  docker build --platform "$demo_platform" -t ioc-financial-assistant-shadi-worker:dev -f "$demo_root/app/Dockerfile" "$demo_root/app"
  docker build --platform "$demo_platform" --target gateway -t ioc-slim-observation-gateway:dev -f "$slim_root/docker/Dockerfile" "$slim_root"
  docker build --platform "$demo_platform" --target runtime -t ioc-slim-trace-stack:dev "$slim_root/services/trace-stack"
  docker build --platform "$demo_platform" -t ioc-financial-a2a-adapter:dev -f "$demo_root/adapter/Dockerfile" "$repo_root"
  docker build --platform "$demo_platform" -t ioc-financial-chat-ui:dev "$demo_root/app/chat-ui"
}

build_sre_runtime() {
  docker build --platform "$demo_platform" --target worker-runtime -t ioc-slim-shadi-worker-runtime:dev -f "$slim_root/docker/Dockerfile" "$slim_root"
  docker build --platform "$demo_platform" --target sre-agent-shadi-controller -t ioc-sre-agent-shadi:dev -f "$repo_root/demos/docker-compose/agentbridge-sre/Dockerfile" "$repo_root"
  docker build --platform "$demo_platform" -t ioc-sre-demo-ui:dev "$demo_root/ui"
}

build_demo_runtime() {
  case "$demo" in
    sre) build_sre_runtime ;;
    financial) build_financial_runtime ;;
    noa)
      docker build --platform "$demo_platform" -t ioc-noa-agent:dev -f "$demo_root/Dockerfile" "$repo_root"
      docker build --platform "$demo_platform" -t ioc-noa-demo-ui:dev "$demo_root/ui"
      ;;
  esac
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
    ensure_cfn_audit_database
    # A new SLIM node invalidates existing in-memory SLIM connections. Recreate
    # participants on each demo run so repeatable allow/block flows do not use
    # stale channels from a previous stack.
    # OXP includes successful one-shot initialization containers. `up --wait`
    # treats their completion as a terminal state, so start detached and wait
    # only for the CFN after the demo bootstrap has completed.
    if [ "$demo" = noa ]; then
      compose up -d --no-build --force-recreate demo-noa-ui enforcement-explorer-ui
    else
      compose up -d --no-build --force-recreate
    fi
    # The CFN snapshots its workspace list at startup. The bootstrap associates
    # the Default Workspace only after the CFN has registered, so reload it once
    # before the AgentBridge begins accepting requests.
    compose restart ioc-scale-cfn-svc
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    compose restart demo-agentbridge
    ;;
  verify)
    compose exec -T enforcement-explorer-ui sh -ec 'wget -qO- http://127.0.0.1/env-config.js | grep -F "http://127.0.0.1:18082"'
    if [ "$demo" = financial ]; then
      compose exec -T financial-a2a-adapter wget -qO- http://127.0.0.1:8080/healthz
    elif [ "$demo" = noa ]; then
      compose exec -T demo-noa-ui wget -qO- http://127.0.0.1/healthz
      compose exec -T demo-noa-ui wget -qO- http://127.0.0.1/stats
      compose exec -T noa-trip-planner python -c "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8125/health', timeout=3).read().decode())"
    else
      compose ps --status running
    fi
    ;;
  cf-stop) compose stop ioc-scale-cfn-svc ;;
  cf-start)
    compose up -d --wait --no-deps ioc-scale-cfn-svc
    # The cached gRPC channel may remain in reconnect backoff after CFN restarts.
    # Restart AgentBridge so the next demo beat dials the healthy CFN immediately.
    compose restart demo-agentbridge
    ;;
  reset) compose exec -T postgres psql -U postgres -d ioc_enforcement_proxy -c 'TRUNCATE TABLE audit_records' ;;
  down) compose --profile legacy-ce down ;;
esac
