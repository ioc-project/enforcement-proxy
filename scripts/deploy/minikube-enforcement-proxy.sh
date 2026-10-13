#!/usr/bin/env bash
# Build, load and deploy the explicitly selected adapter package to Minikube.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CHART="${ROOT}/deployments/helm/ioc-enforcement-proxy"
LOCAL_VALUES="${ROOT}/deployments/local/minikube/values.yaml"
PROFILE="${MINIKUBE_PROFILE:-minikube}"
NAMESPACE="${KUBERNETES_NAMESPACE:-ioc-enforcement}"
RELEASE="${KUBERNETES_RELEASE:-ep}"
VALUES="${KUBERNETES_VALUES:-}"
ENVOY_CONFIG="${KUBERNETES_ENVOY_CONFIG:-${CHART}/examples/envoy.yaml}"
SIDECAR_SPEC="${KUBERNETES_SIDECAR_SPEC:-${CHART}/examples/sidecar-spec.yaml}"
ADAPTER="${KUBERNETES_ADAPTER:-envoy}"
case "$ADAPTER" in envoy|shadi) ;; *) echo "KUBERNETES_ADAPTER must be envoy or shadi" >&2; exit 2 ;; esac

MEDIATION_CORE_IMAGE="ioc-scaling-enforcement-mediation:integration"
SIDECAR_IMAGE="ioc-composed-sidecar:integration"
WASM_IMAGE="ioc-composed-wasm:integration"
SHADI_IMAGE="ioc-enforcement-shadi-verifier:dev"
FRONTEND_IMAGE="ioc-enforcement-proxy-ui:dev"

usage() {
  cat <<'EOF'
Usage: scripts/deploy/minikube-enforcement-proxy.sh build|load|deploy|wait|run

Environment:
  MINIKUBE_PROFILE          Minikube profile and kube context (default: minikube)
  KUBERNETES_NAMESPACE      Helm namespace (default: ioc-enforcement)
  KUBERNETES_RELEASE        Helm release (default: ep)
  KUBERNETES_VALUES         Required values file for deploy/run
  KUBERNETES_ADAPTER        envoy (default) or shadi; overrides values.adapter
  KUBERNETES_ENVOY_CONFIG   Envoy bootstrap file passed with --set-file
  KUBERNETES_SIDECAR_SPEC   Mediation route spec passed with --set-file
  GITHUB_TOKEN              Required by build for the private CF Go module

The namespace Secrets referenced by the values file must already exist. This
script does not create credentials or install a CF fixture.
EOF
}

require_command() {
  command -v "$1" >/dev/null 2>&1 || { echo "required command is missing: $1" >&2; exit 2; }
}

require_profile() {
  require_command minikube
  minikube status -p "${PROFILE}" >/dev/null
}

require_deployment_inputs() {
  [[ -n "${VALUES}" ]] || { echo "set KUBERNETES_VALUES to a deployment values file" >&2; exit 2; }
  [[ -f "${VALUES}" ]] || { echo "KUBERNETES_VALUES does not exist: ${VALUES}" >&2; exit 2; }
  if [[ "$ADAPTER" == envoy ]]; then
    [[ -f "${ENVOY_CONFIG}" ]] || { echo "Envoy config does not exist: ${ENVOY_CONFIG}" >&2; exit 2; }
    [[ -f "${SIDECAR_SPEC}" ]] || { echo "sidecar spec does not exist: ${SIDECAR_SPEC}" >&2; exit 2; }
  fi
  require_command helm
  chart_args=(-f "$LOCAL_VALUES" -f "$VALUES" --set "adapter=$ADAPTER")
  if [[ "$ADAPTER" == envoy ]]; then
    chart_args+=(--set-file "proxy.envoyConfig=$ENVOY_CONFIG" --set-file "proxy.sidecarSpec=$SIDECAR_SPEC")
  fi
  # Validate required configuration before any build, image load or cluster change.
  helm template "$RELEASE" "$CHART" "${chart_args[@]}" >/dev/null
}

build_images() {
  require_command docker
  [[ -n "${GITHUB_TOKEN:-}" ]] || { echo "export GITHUB_TOKEN with private CF module read access" >&2; exit 2; }
  docker build --secret id=github_token,env=GITHUB_TOKEN \
    -f "${ROOT}/deployments/docker/Dockerfile.ioc-mediation-core" \
    -t "${MEDIATION_CORE_IMAGE}" "${ROOT}"
  if [[ "$ADAPTER" == shadi ]]; then
    docker build --secret id=github_token,env=GITHUB_TOKEN \
      -f "$ROOT/deployments/docker/Dockerfile.ioc-shadi-verifier" -t "$SHADI_IMAGE" "$ROOT"
  else
    docker build --secret id=github_token,env=GITHUB_TOKEN \
      -f "${ROOT}/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" \
      -t "${SIDECAR_IMAGE}" "${ROOT}"
    docker build -f "${ROOT}/deployments/docker/Dockerfile.traceparent-wasm" \
      -t "${WASM_IMAGE}" "${ROOT}"
  fi
  docker build -f "$ROOT/deployments/docker/Dockerfile.enforcement-proxy-frontend" \
    -t "$FRONTEND_IMAGE" "$ROOT/frontend"
}

load_images() {
  require_profile
  images=("$MEDIATION_CORE_IMAGE" "$FRONTEND_IMAGE")
  if [[ "$ADAPTER" == shadi ]]; then images+=("$SHADI_IMAGE"); else images+=("$SIDECAR_IMAGE" "$WASM_IMAGE"); fi
  minikube image load -p "$PROFILE" --overwrite=true "${images[@]}"
}

deploy_chart() {
  require_deployment_inputs
  require_command helm
  helm upgrade --install "${RELEASE}" "${CHART}" \
    --kube-context "${PROFILE}" \
    --namespace "${NAMESPACE}" --create-namespace \
    "${chart_args[@]}"
}

wait_for_release() {
  require_command kubectl
  kubectl --context "${PROFILE}" -n "${NAMESPACE}" wait \
    --for=condition=Available deployment \
    -l "app.kubernetes.io/instance=${RELEASE}" --timeout=180s
}

case "${1:-}" in
  build) build_images ;;
  load) load_images ;;
  deploy) deploy_chart ;;
  wait) wait_for_release ;;
  run) require_deployment_inputs; build_images; load_images; deploy_chart; wait_for_release ;;
  -h|--help|help) usage ;;
  *) usage >&2; exit 2 ;;
esac
