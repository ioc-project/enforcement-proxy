#!/usr/bin/env bash
# Boot the local enforcement runtime against an externally available CF endpoint.
# The script never starts, configures, or simulates CF.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
runtime_env="${RUNTIME_ENV:-${root}/deployments/compose/enforcement-proxy-runtime/integration.env}"
runtime_compose="${root}/deployments/compose/enforcement-proxy-runtime/compose.yaml"
sidecar_spec="${SIDECAR_SPEC:-${root}/deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml}"

usage() {
  cat <<'EOF'
Usage: scripts/run-enforcement-proxy-runtime.sh [up|down|config] [docker-compose arguments...]

Environment:
  RUNTIME_ENV         local enforcement runtime environment file
  SIDECAR_SPEC       local sidecar mediation route specification
  RUNTIME_BUILD=1    build local runtime images before starting containers
  LOCAL_CFN_SOURCE   local ioc-scale-cfn-svc checkout (only when building)

`up` starts the proxy audit BFF, PostgreSQL, Envoy sidecar and test upstream.
It requires an already available CF endpoint configured in RUNTIME_ENV.
`down` stops only this enforcement runtime.
EOF
}

require_file() {
  if [[ ! -f "$1" ]]; then
    echo "missing required file: $1" >&2
    exit 2
  fi
}

require_directory() {
  if [[ ! -d "$1" ]]; then
    echo "missing required directory: $1" >&2
    exit 2
  fi
}

local_cfn_source="${LOCAL_CFN_SOURCE:-${root}/../ioc-scale-cfn-svc}"
if [[ "${local_cfn_source}" != /* ]]; then
  local_cfn_source="${root}/deployments/compose/enforcement-proxy-runtime/${local_cfn_source}"
fi

case "${1:-up}" in
  -h|--help|help)
    usage
    exit 0
    ;;
esac

require_file "${runtime_env}"

case "${1:-up}" in
  up)
    shift || true
    require_file "${sidecar_spec}"
    compose_args=(docker compose --env-file "${runtime_env}" -f "${runtime_compose}" up)
    if [[ "${RUNTIME_BUILD:-0}" == "1" ]]; then
      require_directory "${local_cfn_source}"
      compose_args+=(--build)
    fi
    exec "${compose_args[@]}" "$@"
    ;;
  down)
    shift || true
    exec docker compose --env-file "${runtime_env}" -f "${runtime_compose}" down "$@"
    ;;
  config)
    shift || true
    require_file "${sidecar_spec}"
    exec docker compose --env-file "${runtime_env}" -f "${runtime_compose}" config "$@"
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
