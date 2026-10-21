#!/usr/bin/env bash
# Boot the local enforcement runtime against an externally available CF endpoint.
# The script never starts, configures, or simulates CF.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
runtime_env="${RUNTIME_ENV:-${root}/deployments/compose/enforcement-proxy-runtime/integration.env}"
runtime_compose="${root}/deployments/compose/enforcement-proxy-runtime/compose.yaml"
sidecar_spec="${SIDECAR_SPEC:-${root}/deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml}"

usage() {
  cat <<'EOF'
Usage: make dev adapter=shadi|envoy infra=docker action=up|doctor|config|build|status|logs|down images=local|pull build=true|false
       make dev-help

Environment:
  RUNTIME_ENV         local enforcement runtime environment file
  RUNTIME_FLAVOR      legacy direct-script selector: envoy or agentbridge
  SIDECAR_SPEC        local route specification, required only for envoy
  RUNTIME_BUILD=1     legacy direct-script opt-in to builds
  RUNTIME_IMAGES     local (default) or pull; make images= overrides it
  CF_REGISTRY        Published image registry (default ghcr.io/cisco-eti)
  ENFORCEMENT_*_TAG   Per-service tags (local default dev, published default latest)
  RUNTIME_WAIT_TIMEOUT  Compose startup timeout in seconds (default 120)
  GITHUB_TOKEN       GitHub token used only as a BuildKit secret when building

`up` starts the selected adapter plus the shared audit BFF and PostgreSQL.
It requires an already available CF endpoint configured in RUNTIME_ENV.
Make defaults: shadi, docker, up, images=local, build=true. Use build=false to reuse local images.
images=pull downloads selected published enforcement images, then starts with --no-build.
The internal agentbridge profile implements the SHADi verifier, not the removed relay.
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
  token="$(enforcement_dotenv GITHUB_TOKEN "$runtime_env")"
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
case "${DEV_INFRA:-docker}" in
  docker) ;;
  *) echo "dev supports infra=docker only; use the explicit Helm commands for Kubernetes" >&2; exit 2 ;;
esac
case "${action}" in
  up|doctor|build|status|logs|down)
    [[ $# -eq 0 ]] || { echo "${action} accepts no extra arguments (volumes are preserved)" >&2; exit 2; } ;;
  config) ;;
  *) usage >&2; exit 2 ;;
esac
if [[ "${DEV_BUILD+x}" == x ]]; then
  case "${DEV_BUILD}" in
    true) RUNTIME_BUILD=1 ;;
    false) RUNTIME_BUILD=0 ;;
    *) echo "build must be true or false" >&2; exit 2 ;;
  esac
fi
# Profiles are additive in Compose. Override both shell and dotenv selections;
# the explicit --profile below is the only selection made by this launcher.
export COMPOSE_PROFILES=""
compose=(docker compose --env-file "${runtime_env}" -f "${runtime_compose}")

if [[ "${action}" == "up" || "${action}" == "config" || "${action}" == "build" || "${action}" == "doctor" ]]; then
  source "$root/scripts/lib/enforcement-images.sh"
  ENFORCEMENT_ENV_FILES=("$runtime_env")
  ENFORCEMENT_LOCAL_ENV_FILES=("$runtime_env")
  runtime_images="${DEV_IMAGES:-$(enforcement_setting RUNTIME_IMAGES)}"
  enforcement_resolve_images "${runtime_images:-local}"
  if [[ "${DEV_ADAPTER+x}" == x ]]; then
    case "${DEV_ADAPTER}" in
      shadi) RUNTIME_FLAVOR=agentbridge ;;
      envoy) RUNTIME_FLAVOR=envoy ;;
      *) echo "adapter must be shadi or envoy" >&2; exit 2 ;;
    esac
  fi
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

pull_runtime_images() {
  local services=(mediation-core frontend)
  if [[ "$RUNTIME_FLAVOR" == envoy ]]; then services+=(sidecar-installer traceparent-wasm-installer)
  else services+=(agentbridge); fi
  "${compose[@]}" --profile "$RUNTIME_FLAVOR" pull --policy always "${services[@]}"
}

require_runtime_buildable() {
  local refs=("$MEDIATION_CORE_IMAGE" "$FRONTEND_IMAGE")
  if [[ "$RUNTIME_FLAVOR" == envoy ]]; then refs+=("$SIDECAR_IMAGE" "$TRACEPARENT_WASM_IMAGE")
  else refs+=("$SHADI_VERIFIER_IMAGE"); fi
  enforcement_require_buildable "${refs[@]}"
}

case "${action}" in
  up)
    wait_timeout="${RUNTIME_WAIT_TIMEOUT:-120}"
    [[ "${wait_timeout}" =~ ^[1-9][0-9]*$ ]] || { echo "RUNTIME_WAIT_TIMEOUT must be positive seconds" >&2; exit 2; }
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
          echo "existing ${service} belongs to the other flavor; run make dev action=down before switching" >&2
          exit 2
          ;;
      esac
    done <<< "${existing_services}"
    compose_args=("${compose[@]}" --profile "${RUNTIME_FLAVOR}" up -d --wait --wait-timeout "${wait_timeout}")
    if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then
      pull_runtime_images
      compose_args+=(--no-build)
    elif [[ "${RUNTIME_BUILD:-0}" == "1" ]]; then
      load_github_token_from_runtime_env
      require_environment_variable GITHUB_TOKEN
      require_runtime_buildable
      compose_args+=(--build)
    else
      compose_args+=(--no-build)
    fi
    if [[ "$RUNTIME_FLAVOR" == envoy ]]; then
      # Installer volumes can change while an existing Envoy still maps the old library/Wasm.
      # Wait for the normal dependency graph, then reload only Envoy; PostgreSQL stays running.
      "${compose_args[@]}"
      exec "${compose[@]}" --profile envoy up -d --wait --wait-timeout "$wait_timeout" \
        --no-build --no-deps --force-recreate envoy
    fi
    exec "${compose_args[@]}"
    ;;
  down)
    exec "${compose[@]}" --profile '*' down
    ;;
  status)
    exec "${compose[@]}" --profile '*' ps --all
    ;;
  logs)
    exec "${compose[@]}" --profile '*' logs --follow --tail 100
    ;;
  build)
    if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then pull_runtime_images; exit; fi
    load_github_token_from_runtime_env
    require_environment_variable GITHUB_TOKEN
    require_runtime_buildable
    exec "${compose[@]}" --profile "${RUNTIME_FLAVOR}" build
    ;;
  doctor)
    command -v python3 >/dev/null || { echo "python3 required for doctor" >&2; exit 2; }
    docker info >/dev/null
    "${compose[@]}" --profile "${RUNTIME_FLAVOR}" config --format json | python3 -c '
import json, pathlib, subprocess, sys
model = json.load(sys.stdin)
for service in model["services"].values():
    for mount in service.get("volumes", []):
        if mount.get("type") != "bind":
            continue
        source = pathlib.Path(mount["source"])
        if not source.exists():
            sys.exit("missing bind source: " + str(source))
        if mount["target"] == "/run/shadi-verifier":
            for name in ("config.json", "ca.crt", "server.crt", "server.key"):
                if not (source / name).is_file():
                    sys.exit("missing verifier file: " + str(source / name))
for network in model.get("networks", {}).values():
    if network.get("external"):
        subprocess.run(["docker", "network", "inspect", network["name"]], check=True, stdout=subprocess.DEVNULL)
print("Dev prerequisites OK. CF connectivity, host certificate identities and application readiness still require live validation.")
'
    ;;
  config)
    exec "${compose[@]}" --profile "${RUNTIME_FLAVOR}" config "$@"
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
