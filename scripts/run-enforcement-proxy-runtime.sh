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
Usage: scripts/run-enforcement-proxy-runtime.sh up
       scripts/run-enforcement-proxy-runtime.sh [down|config] [docker-compose arguments...]

Environment:
  RUNTIME_ENV         local enforcement runtime environment file
  RUNTIME_FLAVOR      required for up/config: envoy or agentbridge (shell overrides RUNTIME_ENV)
  SIDECAR_SPEC        local route specification, required only for envoy
  RUNTIME_BUILD=1    build local runtime images before starting containers
  GITHUB_TOKEN       GitHub token used only as a BuildKit secret when building

`up` starts the selected adapter plus the shared audit BFF and PostgreSQL.
It requires an already available CF endpoint configured in RUNTIME_ENV.
Set RUNTIME_FLAVOR in RUNTIME_ENV; an explicit shell value takes precedence.
`up` refuses an existing other flavor; run `down` before changing flavors.
`down` covers both profiles, preserves volumes, and leaves external CF/SLIM alone.
EOF
}

require_file() {
  if [[ ! -f "$1" ]]; then
    echo "missing required file: $1" >&2
    exit 2
  fi
}

require_environment_variable() {
  if [[ -z "${!1:-}" ]]; then
    echo "missing required environment variable: $1" >&2
    exit 2
  fi
}

load_github_token_from_runtime_env() {
  if [[ -n "${GITHUB_TOKEN:-}" ]]; then
    return
  fi

  local token
  token="$(awk -F= '/^GITHUB_TOKEN=/{sub(/^[^=]*=/, ""); print; exit}' "${runtime_env}")"
  if [[ -n "${token}" ]]; then
    export GITHUB_TOKEN="${token}"
  fi
}

case "${1:-up}" in
  -h|--help|help)
    usage
    exit 0
    ;;
esac

require_file "${runtime_env}"

action="${1:-up}"
shift || true
# Profiles are additive in Compose. Override both shell and dotenv selections;
# the explicit --profile below is the only selection made by this launcher.
export COMPOSE_PROFILES=""
compose=(docker compose --env-file "${runtime_env}" -f "${runtime_compose}")

if [[ "${action}" == "up" || "${action}" == "config" ]]; then
  # Read only a literal selector; never source/evaluate the Compose env file.
  # An explicitly set shell value (even empty) takes precedence.
  if [[ "${RUNTIME_FLAVOR+x}" != x ]]; then
    RUNTIME_FLAVOR="$(awk '
      /^[[:space:]]*(export[[:space:]]+)?RUNTIME_FLAVOR[[:space:]]*=/ {
        sub(/^[^=]*=[[:space:]]*/, "")
        sub(/[[:space:]]+#.*$/, "")
        sub(/[[:space:]]*$/, "")
        quote = substr($0, 1, 1)
        if ((quote == "\"" || quote == sprintf("%c", 39)) && substr($0, length($0), 1) == quote)
          $0 = substr($0, 2, length($0) - 2)
        value = $0
      }
      END { print value }
    ' "${runtime_env}")"
  fi
  case "${RUNTIME_FLAVOR:-}" in
    envoy|agentbridge) ;;
    *) echo "set RUNTIME_FLAVOR=envoy or RUNTIME_FLAVOR=agentbridge explicitly" >&2; exit 2 ;;
  esac
  if [[ "${RUNTIME_FLAVOR}" == "envoy" ]]; then
    require_file "${sidecar_spec}"
    # Pass the same validated path into Compose, including custom overrides.
    export SIDECAR_SPEC="$(cd "$(dirname "${sidecar_spec}")" && pwd)/$(basename "${sidecar_spec}")"
  fi
fi

case "${action}" in
  up)
    # An explicitly named service auto-enables its profile in Compose. Do not
    # allow trailing service/option arguments to override the selected graph.
    if [[ $# -ne 0 ]]; then
      echo "up accepts no extra arguments; select only RUNTIME_FLAVOR and RUNTIME_BUILD" >&2
      exit 2
    fi
    # Include stopped/restarting containers, not just currently running ones.
    # Fail if Docker status cannot be checked; never start under uncertain state.
    existing_services="$("${compose[@]}" --profile '*' ps --all --services)"
    while IFS= read -r service; do
      case "${RUNTIME_FLAVOR}:${service}" in
        envoy:agentbridge|agentbridge:envoy|agentbridge:sidecar-installer|agentbridge:traceparent-wasm-installer|agentbridge:upstream)
          echo "existing ${service} belongs to the other flavor; run make enforcement-proxy-runtime-down before switching" >&2
          exit 2
          ;;
      esac
    done <<< "${existing_services}"
    compose_args=("${compose[@]}" --profile "${RUNTIME_FLAVOR}" up -d)
    if [[ "${RUNTIME_BUILD:-0}" == "1" ]]; then
      load_github_token_from_runtime_env
      require_environment_variable GITHUB_TOKEN
      compose_args+=(--build)
    fi
    exec "${compose_args[@]}"
    ;;
  down)
    exec "${compose[@]}" --profile '*' down "$@"
    ;;
  config)
    exec "${compose[@]}" --profile "${RUNTIME_FLAVOR}" config "$@"
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
