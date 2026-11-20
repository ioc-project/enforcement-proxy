#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Build/load/deploy the canonical identity controller.
# Per-MAS adapter resources, credentials and routes are owned by the controller.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CHART="${ROOT}/deployments/helm/ioc-enforcement-proxy"
LOCAL="${ROOT}/deployments/local/minikube"
LOCAL_VALUES="${LOCAL}/operator.values.yaml"
PROFILE="${MINIKUBE_PROFILE:-minikube}"
NAMESPACE="${KUBERNETES_NAMESPACE:-ioc-enforcement}"
RELEASE="${KUBERNETES_RELEASE:-ep}"
VALUES="${KUBERNETES_VALUES:-}"
WAIT_TIMEOUT="${KUBERNETES_WAIT_TIMEOUT:-180s}"
source "$ROOT/scripts/lib/enforcement-images.sh"
image_env="${KUBERNETES_ENV:-$LOCAL/.env}"
if [[ -n "${KUBERNETES_ENV:-}" && ! -f "$image_env" ]]; then echo "KUBERNETES_ENV does not exist: $image_env" >&2; exit 2; fi
ENFORCEMENT_ENV_FILES=("$image_env")
ENFORCEMENT_LOCAL_ENV_FILES=("$image_env")
image_mode="$(enforcement_setting KUBERNETES_IMAGES)"
enforcement_resolve_images "${image_mode:-local}"
build_enabled="${KUBERNETES_BUILD:-true}"
case "$build_enabled" in true|false) ;; *) echo "build must be true or false" >&2; exit 2 ;; esac

# Read the final rendered references: the same merged values control build, load and deploy.
image_ref() {
  python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get(sys.argv[2], ""))' "$image_refs" "$1"
}
cleanup_generated_files() {
  rm -f "${cf_values:-}" "${image_values:-}" "${image_refs:-}"
}

usage() {
  cat <<'EOF'
Usage: scripts/deploy/minikube-enforcement-proxy.sh images|build|load|deploy|wait|run|status|uninstall

  images     list final enforcement image references without changing Docker or the cluster
  build      prepare selected images (local build, or pull published images)
  load       load them into Minikube (pulls first in published mode)
  deploy     install the controller with authoritative identity/install values
  wait       wait for every Deployment of the release to roll out
  run        prepare images, load, deploy, then wait for rollout
  status     show the release's pods, Services and PVCs
  uninstall  remove the Helm release; KUBERNETES_PURGE=true also deletes its namespace

Environment:
  MINIKUBE_PROFILE          Minikube profile and kube context (default: minikube)
  KUBERNETES_NAMESPACE      Helm namespace (default: ioc-enforcement)
  KUBERNETES_RELEASE        Helm release (default: ep)
  KUBERNETES_VALUES         Optional values file applied last
  KUBERNETES_IMAGES         local (default) or pull; make images= overrides it
  KUBERNETES_ENV            Optional image settings .env (default: deployments/local/minikube/.env)
  KUBERNETES_BUILD          true (default) or false; run can reuse existing local images
  CF_REGISTRY
  ENFORCEMENT_SIDECAR_TAG ENFORCEMENT_WASM_TAG ENFORCEMENT_SHADI_TAG
                            Registry/tags; local tags default dev, published tags default latest
  KUBERNETES_WAIT_TIMEOUT   Rollout timeout (default: 180s)
  ENFORCEMENT_PLATFORM      Build architecture (default: this host's; same name as in the CF stack)
  GITHUB_TOKEN              Required by build for the private CF Go module

CF is expected from the ioc-scale-cf-deployment stack on this host (host.minikube.internal:9003, plaintext).
EOF
}

require_command() {
  command -v "$1" >/dev/null 2>&1 || { echo "required command is missing: $1" >&2; exit 2; }
}

require_profile() {
  require_command minikube
  minikube status -p "${PROFILE}" >/dev/null
}

platform() {
  if [[ -n "${ENFORCEMENT_PLATFORM:-}" ]]; then echo "${ENFORCEMENT_PLATFORM}"; return; fi
  case "$(uname -m)" in arm64|aarch64) echo linux/arm64 ;; *) echo linux/amd64 ;; esac
}

# Pods do not always resolve host.minikube.internal (the cluster DNS can lack the record even though the node
# has it), so resolve the host's address on the node and hand it to the chart. Empty when it cannot be
# resolved, in which case the hostname in values.yaml stays. KUBERNETES_CF_ADDRESS (host:port) wins.
cf_address_values() {
  local address="${KUBERNETES_CF_ADDRESS:-}" ip out
  if [[ -z "$address" ]] && command -v minikube >/dev/null 2>&1 && minikube status -p "$PROFILE" >/dev/null 2>&1; then
    ip="$(minikube ssh -p "$PROFILE" -- getent hosts host.minikube.internal 2>/dev/null | awk '{ print $1; exit }' | tr -d '\r')"
    [[ -z "$ip" ]] || address="${ip}:${KUBERNETES_CF_PORT:-9003}"
  fi
  [[ -n "$address" ]] || return 0
  out="$(mktemp "${TMPDIR:-/tmp}/cf-address.XXXXXX")"
  printf 'operator:\n  runtime:\n    CF_ENFORCEMENT_ADDRESS: "%s"\n' "$address" > "$out"
  echo "$out"
}

require_deployment_inputs() {
  if [[ -n "${image_refs:-}" ]]; then return; fi
  [[ -n "${VALUES}" && -f "${VALUES}" ]] || { echo "KUBERNETES_VALUES must select canonical identity/controller installation values" >&2; exit 2; }
  require_command helm
  require_command python3
  image_values="$(mktemp "${TMPDIR:-/tmp}/image-values.XXXXXX")"
  image_refs="$(mktemp "${TMPDIR:-/tmp}/image-refs.XXXXXX")"
  trap cleanup_generated_files EXIT
  python3 "$ROOT/scripts/deploy/image_values.py" values > "$image_values"
  chart_args=(-f "$LOCAL_VALUES" -f "$image_values")
  cf_values="$(cf_address_values)"
  if [[ -n "$cf_values" ]]; then chart_args+=(-f "$cf_values"); fi
  if [[ -n "${VALUES}" ]]; then chart_args+=(-f "$VALUES"); fi
  # Validate required configuration before any build, image load or cluster change.
  helm template "$RELEASE" "$CHART" "${chart_args[@]}" | python3 "$ROOT/scripts/deploy/image_values.py" references > "$image_refs"
}

build_images() {
  require_command docker
  [[ -n "${GITHUB_TOKEN:-}" ]] || { echo "export GITHUB_TOKEN with private CF module read access" >&2; exit 2; }
  local component ref
  for component in sidecar wasm shadi shadiHost slimMcpHost operator mcpGuard nodeGuard openshellMiddleware; do
    ref="$(image_ref "$component")"
    enforcement_require_buildable "$ref"
  done
  local arch; arch="$(platform)"
  if [[ -n "$(image_ref nodeGuard)" ]]; then
    docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
      -f "$ROOT/deployments/docker/Dockerfile.ioc-node-guard" -t "$(image_ref nodeGuard)" "$ROOT"
  fi
  if [[ -n "$(image_ref openshellMiddleware)" ]]; then
    docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
      -f "$ROOT/deployments/docker/Dockerfile.ioc-openshell-middleware" -t "$(image_ref openshellMiddleware)" "$ROOT"
  fi
  if [[ -n "$(image_ref mcpGuard)" ]]; then
    docker build --platform "$arch" -f "$ROOT/deployments/docker/Dockerfile.mcp-ingress-guard" \
      -t "$(image_ref mcpGuard)" "$ROOT"
  fi
  if [[ -n "$(image_ref operator)" ]]; then
    docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
      -f "$ROOT/deployments/docker/Dockerfile.ioc-operator" -t "$(image_ref operator)" "$ROOT"
  fi
  if [[ -n "$(image_ref shadi)" ]]; then
    docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
      -f "$ROOT/deployments/docker/Dockerfile.ioc-shadi-verifier" -t "$(image_ref shadi)" "$ROOT"
  fi
  if [[ -n "$(image_ref shadiHost)" ]]; then
    docker build --platform "$arch" -f "$ROOT/deployments/docker/Dockerfile.ioc-shadi-host" \
      -t "$(image_ref shadiHost)" "$ROOT"
  fi
  if [[ -n "$(image_ref slimMcpHost)" ]]; then
    docker build --platform "$arch" -f "$ROOT/deployments/docker/Dockerfile.ioc-slim-mcp-host" \
      -t "$(image_ref slimMcpHost)" "$ROOT"
  fi
  if [[ -n "$(image_ref sidecar)" ]]; then
    # The Go plugin the sidecar installs must match Envoy's architecture.
    docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
      -f "${ROOT}/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" \
      -t "$(image_ref sidecar)" "${ROOT}"
  fi
  if [[ -n "$(image_ref wasm)" ]]; then
    docker build --platform "$arch" -f "${ROOT}/deployments/docker/Dockerfile.traceparent-wasm" \
      -t "$(image_ref wasm)" "${ROOT}"
  fi
}

selected_images() {
  python3 -c 'import json,sys; print("\n".join(sorted({v for k,v in json.load(open(sys.argv[1])).items() if not k.startswith("_")})))' "$image_refs"
}

pull_images() {
  require_command docker
  local ref
  while IFS= read -r ref; do docker pull --platform "$(platform)" "$ref"; done < <(selected_images)
}

load_images() {
  require_profile
  python3 "$ROOT/scripts/deploy/minikube_images.py" --profile "$PROFILE" \
    --references "$image_refs" --mode "$ENFORCEMENT_IMAGE_MODE" --platform "$(platform)"
  images_loaded=true
}

deploy_chart() {
  require_deployment_inputs
  helm upgrade --install "${RELEASE}" "${CHART}" \
    --kube-context "${PROFILE}" \
    --namespace "${NAMESPACE}" --create-namespace \
    "${chart_args[@]}"
  if [[ "${images_loaded:-false}" == true ]]; then
    # A new local build or latest pull can retain the same tag. Recreate enforcement pods so
    # they actually use the images just loaded. Use only
    # the exact rendered resource names that contain our selected enforcement images.
    local deployment deployments=()
    while IFS= read -r deployment; do deployments+=("$deployment"); done < <(
      python3 -c 'import json,sys; print("\n".join(json.load(open(sys.argv[1]))["_deployments"]))' "$image_refs"
    )
    kubectl --context "$PROFILE" -n "$NAMESPACE" rollout restart "${deployments[@]}"
  fi
}

wait_for_release() {
  require_command kubectl
  local deployment
  for deployment in $(kubectl --context "${PROFILE}" -n "${NAMESPACE}" get deployment,daemonset \
      -l "app.kubernetes.io/instance=${RELEASE}" -o name); do
    kubectl --context "${PROFILE}" -n "${NAMESPACE}" rollout status "$deployment" --timeout="${WAIT_TIMEOUT}"
  done
}

show_status() {
  require_command kubectl
  kubectl --context "${PROFILE}" -n "${NAMESPACE}" get pods,svc,pvc -l "app.kubernetes.io/instance=${RELEASE}"
}

uninstall_release() {
  require_command helm
  helm uninstall "${RELEASE}" --kube-context "${PROFILE}" --namespace "${NAMESPACE}"
  if [[ "${KUBERNETES_PURGE:-false}" == true ]]; then
    require_command kubectl
    kubectl --context "${PROFILE}" delete namespace "${NAMESPACE}" --ignore-not-found
  else
    echo "left the namespace and controller installation state in place; set KUBERNETES_PURGE=true to remove them"
  fi
}

case "${1:-}" in
  images) require_deployment_inputs; selected_images ;;
  build) require_deployment_inputs; if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then pull_images; else build_images; fi ;;
  load) require_deployment_inputs; if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then pull_images; fi; load_images ;;
  deploy)
    require_deployment_inputs
    if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then require_command kubectl; pull_images; load_images; fi
    deploy_chart ;;
  wait) wait_for_release ;;
  run)
    require_command kubectl
    require_deployment_inputs
    if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then pull_images
    elif [[ "$build_enabled" == true ]]; then build_images; fi
    load_images; deploy_chart; wait_for_release ;;
  status) show_status ;;
  uninstall) uninstall_release ;;
  -h|--help|help) usage ;;
  *) usage >&2; exit 2 ;;
esac
