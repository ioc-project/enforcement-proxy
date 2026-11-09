#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Build/load/deploy the canonical identity controller and optional shared audit services.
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
CERT_DIR="${KUBERNETES_DEV_CERT_DIR:-${LOCAL}/.certs}"
WAIT_TIMEOUT="${KUBERNETES_WAIT_TIMEOUT:-180s}"
# Same variable, host ports and 127.0.0.1 binding as the Compose stack's enforcement flavors.
FRONTEND_PORT="${FRONTEND_PORT:-9004}"
BFF_HTTP_PORT="${BFF_HTTP_PORT:-9005}"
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
fullname() {
  if [[ -n "${image_refs:-}" ]]; then image_ref _fullname; return; fi
  local name; name="$(awk '/^fullnameOverride:/ { print $2 }' "$LOCAL_VALUES")"
  echo "${name:-${RELEASE}-ioc-enforcement-proxy}"
}

usage() {
  cat <<'EOF'
Usage: scripts/deploy/minikube-enforcement-proxy.sh images|build|load|secrets|deploy|wait|run|status|forward|uninstall

  images     list final enforcement image references without changing Docker or the cluster
  build      prepare selected images (local build, or pull published images)
  load       load them into Minikube (pulls first in published mode)
  secrets    prepare optional shared journal/database installation credentials
  deploy     install the controller with authoritative identity/install values
  wait       wait for every Deployment of the release to roll out
  run        prepare images, load, secrets, deploy, wait, then forward (until Ctrl-C; KUBERNETES_FORWARD=false skips)
  status     show the release's pods, Services and PVCs
  forward    port-forward the optional shared UI/BFF (Ctrl-C stops)
  uninstall  helm uninstall retains the PVC/Secrets; KUBERNETES_PURGE=true deletes them and the namespace

Environment:
  MINIKUBE_PROFILE          Minikube profile and kube context (default: minikube)
  KUBERNETES_NAMESPACE      Helm namespace (default: ioc-enforcement)
  KUBERNETES_RELEASE        Helm release (default: ep)
  KUBERNETES_VALUES         Optional values file applied last
  KUBERNETES_IMAGES         local (default) or pull; make images= overrides it
  KUBERNETES_ENV            Optional image settings .env (default: deployments/local/minikube/.env)
  KUBERNETES_BUILD          true (default) or false; run can reuse existing local images
  CF_REGISTRY ENFORCEMENT_PROXY_MEDIATION_TAG ENFORCEMENT_PROXY_UI_TAG
  ENFORCEMENT_SIDECAR_TAG ENFORCEMENT_WASM_TAG ENFORCEMENT_SHADI_TAG
                            Registry/tags; local tags default dev, published tags default latest
  KUBERNETES_DEV_CERT_DIR   Where `secrets` writes certificates (default: deployments/local/minikube/.certs)
  KUBERNETES_WAIT_TIMEOUT   Rollout timeout (default: 180s)
  KUBERNETES_FORWARD        run: keep port-forwards open after the rollout (default: true)
  ENFORCEMENT_PLATFORM      Build architecture (default: this host's; same name as in the CF stack)
  GITHUB_TOKEN              Required by build for the private CF Go module
  FRONTEND_PORT BFF_HTTP_PORT
                            Shared UI/BFF host ports (defaults: 9004 and 9005)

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
  for component in mediationCore frontend sidecar wasm shadi shadiHost slimMcpHost operator mcpGuard; do
    ref="$(image_ref "$component")"
    enforcement_require_buildable "$ref"
  done
  local arch; arch="$(platform)"
  if [[ -n "$(image_ref mcpGuard)" ]]; then
    docker build --platform "$arch" -f "$ROOT/deployments/docker/Dockerfile.mcp-ingress-guard" \
      -t "$(image_ref mcpGuard)" "$ROOT"
  fi
  if [[ -n "$(image_ref mediationCore)" ]]; then docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
    -f "${ROOT}/deployments/docker/Dockerfile.ioc-mediation-core" \
    -t "$(image_ref mediationCore)" "${ROOT}"; fi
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
  if [[ -n "$(image_ref frontend)" ]]; then docker build --platform "$arch" -f "$ROOT/deployments/docker/Dockerfile.enforcement-proxy-frontend" \
    -t "$(image_ref frontend)" "$ROOT/frontend"; fi
}

selected_images() {
  local component ref
  for component in mediationCore frontend sidecar wasm shadi shadiHost slimMcpHost operator mcpGuard; do
    ref="$(image_ref "$component")"
    if [[ -n "$ref" ]]; then printf '%s\n' "$ref"; fi
  done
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

# Throwaway CA and leaf certificates under $CERT_DIR; existing files are reused, never overwritten.
ensure_ca() {
  mkdir -p "$CERT_DIR"
  if [[ ! -e "$CERT_DIR/ca.crt" ]]; then
    openssl req -x509 -newkey rsa:2048 -nodes -days "${CERT_DAYS:-30}" -subj "/CN=ioc-dev-ca" \
      -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' \
      -keyout "$CERT_DIR/ca.key" -out "$CERT_DIR/ca.crt" 2>/dev/null
    chmod 600 "$CERT_DIR/ca.key"
  fi
}

issue_cert() { # name subjectAltName extendedKeyUsage
  local name="$1" san="$2" eku="$3" tmp
  [[ ! -e "$CERT_DIR/$name.crt" ]] || return 0
  tmp="$(mktemp -d)"
  openssl req -newkey rsa:2048 -nodes -subj "/CN=$name" -keyout "$CERT_DIR/$name.key" -out "$tmp/$name.csr" 2>/dev/null
  printf 'subjectAltName=%s\nextendedKeyUsage=%s\n' "$san" "$eku" > "$tmp/$name.ext"
  openssl x509 -req -in "$tmp/$name.csr" -CA "$CERT_DIR/ca.crt" -CAkey "$CERT_DIR/ca.key" -CAserial "$CERT_DIR/ca.srl" \
    -CAcreateserial -days "${CERT_DAYS:-30}" -extfile "$tmp/$name.ext" -out "$CERT_DIR/$name.crt" 2>/dev/null
  rm -rf "$tmp"
  chmod 644 "$CERT_DIR/$name.crt" "$CERT_DIR/$name.key"
}

tls_secret() { # secret-name cert-name
  if kubectl --context "$PROFILE" -n "$NAMESPACE" get secret "$1" >/dev/null 2>&1; then
    echo "secret exists, left unchanged: $1"
    return 0
  fi
  kubectl --context "$PROFILE" -n "$NAMESPACE" create secret generic "$1" \
    --from-file=ca.crt="$CERT_DIR/ca.crt" --from-file=tls.crt="$CERT_DIR/$2.crt" --from-file=tls.key="$CERT_DIR/$2.key"
}

create_secrets() {
  require_deployment_inputs
  # Operator-only releases reference existing workload/runtime Secrets.
  [[ -n "$(image_ref mediationCore)" ]] || return 0
  require_command openssl
  require_command kubectl
  require_profile
  local fn; fn="$(fullname)"
  [[ -n "${JOURNAL_CLIENT_URI:-}" ]] || { echo "JOURNAL_CLIENT_URI must select the configured installation journal writer identity" >&2; exit 2; }
  ensure_ca
  kubectl --context "$PROFILE" create namespace "$NAMESPACE" --dry-run=client -o yaml \
    | kubectl --context "$PROFILE" apply -f - >/dev/null
  # Journal: server name journal.internal; the client URI SAN is the chart's journal.writerIdentities default.
  issue_cert journal-server "DNS:journal.internal" serverAuth
  issue_cert journal-client "URI:${JOURNAL_CLIENT_URI}" clientAuth
  tls_secret "${fn}-journal-server" journal-server
  tls_secret "${fn}-journal-client" journal-client
  if ! kubectl --context "$PROFILE" -n "$NAMESPACE" get secret "${fn}-database" >/dev/null 2>&1; then
    kubectl --context "$PROFILE" -n "$NAMESPACE" create secret generic "${fn}-database" \
      --from-literal=password="$(openssl rand -hex 16)"
  else
    echo "secret exists, left unchanged: ${fn}-database"
  fi

}

deploy_chart() {
  require_deployment_inputs
  helm upgrade --install "${RELEASE}" "${CHART}" \
    --kube-context "${PROFILE}" \
    --namespace "${NAMESPACE}" --create-namespace \
    "${chart_args[@]}"
  if [[ "${images_loaded:-false}" == true ]]; then
    # A new local build or latest pull can retain the same tag. Recreate enforcement pods so
    # they actually use the images just loaded. PostgreSQL is a Deployment too, so use only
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
  for deployment in $(kubectl --context "${PROFILE}" -n "${NAMESPACE}" get deployment \
      -l "app.kubernetes.io/instance=${RELEASE}" -o name); do
    kubectl --context "${PROFILE}" -n "${NAMESPACE}" rollout status "$deployment" --timeout="${WAIT_TIMEOUT}"
  done
}

show_status() {
  require_command kubectl
  kubectl --context "${PROFILE}" -n "${NAMESPACE}" get pods,svc,pvc -l "app.kubernetes.io/instance=${RELEASE}"
}

forward_ports() {
  require_deployment_inputs
  [[ -n "$(image_ref mediationCore)" ]] || return 0
  require_command kubectl
  local k
  k=(kubectl --context "${PROFILE}" -n "${NAMESPACE}" port-forward --address 127.0.0.1)
  trap 'kill $(jobs -p) 2>/dev/null || true; cleanup_generated_files' EXIT INT TERM
  if [[ -n "$(image_ref frontend)" ]]; then
    "${k[@]}" "svc/$(image_ref _frontendService)" "${FRONTEND_PORT}:80" &
  fi
  "${k[@]}" "svc/$(image_ref _mediationCoreService)" "${BFF_HTTP_PORT}:8082" &
  echo "UI http://127.0.0.1:${FRONTEND_PORT}  BFF http://127.0.0.1:${BFF_HTTP_PORT}"
  wait
}

uninstall_release() {
  require_command helm
  helm uninstall "${RELEASE}" --kube-context "${PROFILE}" --namespace "${NAMESPACE}"
  if [[ "${KUBERNETES_PURGE:-false}" == true ]]; then
    require_command kubectl
    kubectl --context "${PROFILE}" -n "${NAMESPACE}" delete pvc -l "app.kubernetes.io/instance=${RELEASE}" --ignore-not-found
    kubectl --context "${PROFILE}" delete namespace "${NAMESPACE}" --ignore-not-found
  else
    echo "left the PVC, Secrets and namespace in place; set KUBERNETES_PURGE=true to remove them"
  fi
}

case "${1:-}" in
  images) require_deployment_inputs; selected_images ;;
  build) require_deployment_inputs; if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then pull_images; else build_images; fi ;;
  load) require_deployment_inputs; if [[ "$ENFORCEMENT_IMAGE_MODE" == pull ]]; then pull_images; fi; load_images ;;
  secrets) create_secrets ;;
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
    load_images; create_secrets; deploy_chart; wait_for_release
    # Leave the ports open for the user; KUBERNETES_FORWARD=false ends after the rollout instead.
    if [[ "${KUBERNETES_FORWARD:-true}" == true ]]; then forward_ports; fi ;;
  status) show_status ;;
  forward) forward_ports ;;
  uninstall) uninstall_release ;;
  -h|--help|help) usage ;;
  *) usage >&2; exit 2 ;;
esac
