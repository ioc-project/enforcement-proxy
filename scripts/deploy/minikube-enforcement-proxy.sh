#!/usr/bin/env bash
# Build, load and deploy the explicitly selected adapter package to Minikube, aligned with the
# ioc-scale-cf-deployment Compose stack (CF endpoint, defaults, host ports). Local development only.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CHART="${ROOT}/deployments/helm/ioc-enforcement-proxy"
LOCAL="${ROOT}/deployments/local/minikube"
LOCAL_VALUES="${LOCAL}/values.yaml"
PROFILE="${MINIKUBE_PROFILE:-minikube}"
NAMESPACE="${KUBERNETES_NAMESPACE:-ioc-enforcement}"
RELEASE="${KUBERNETES_RELEASE:-ep}"
VALUES="${KUBERNETES_VALUES:-}"
ADAPTER="${KUBERNETES_ADAPTER:-envoy}"
case "$ADAPTER" in envoy|shadi) ;; *) echo "KUBERNETES_ADAPTER must be envoy or shadi" >&2; exit 2 ;; esac
ADAPTER_VALUES="${LOCAL}/${ADAPTER}.values.yaml"
ENVOY_CONFIG="${KUBERNETES_ENVOY_CONFIG:-${LOCAL}/envoy.yaml}"
SIDECAR_SPEC="${KUBERNETES_SIDECAR_SPEC:-${LOCAL}/sidecar-spec.yaml}"
SHADI_CONFIG="${KUBERNETES_SHADI_CONFIG:-${CHART}/examples/shadi-hosts.json}"
CERT_DIR="${KUBERNETES_DEV_CERT_DIR:-${LOCAL}/.certs}"
WAIT_TIMEOUT="${KUBERNETES_WAIT_TIMEOUT:-180s}"
# Same variable, host ports and 127.0.0.1 binding as the Compose stack's enforcement flavors.
FRONTEND_PORT="${FRONTEND_PORT:-9004}"
BFF_HTTP_PORT="${BFF_HTTP_PORT:-9005}"
ENVOY_HTTP_PORT="${ENVOY_HTTP_PORT:-9010}"
ENVOY_OUTBOUND_HTTP_PORT="${ENVOY_OUTBOUND_HTTP_PORT:-9011}"
ENVOY_ADMIN_PORT="${ENVOY_ADMIN_PORT:-9012}"
SHADI_VERIFIER_PORT="${SHADI_VERIFIER_PORT:-9013}"

# Image references come from the local values file, the single place they are defined.
image_ref() {
  awk -v key="$1" '$1 == key ":" { r = ""; t = ""; gsub(/[{},]/, "");
    for (i = 1; i <= NF; i++) { if ($i == "repository:") r = $(i + 1); if ($i == "tag:") t = $(i + 1) }
    if (r != "") print r ":" t }' "$LOCAL_VALUES"
}
fullname() {
  local name; name="$(awk '/^fullnameOverride:/ { print $2 }' "$LOCAL_VALUES")"
  echo "${name:-${RELEASE}-ioc-enforcement-proxy}"
}

usage() {
  cat <<'EOF'
Usage: scripts/deploy/minikube-enforcement-proxy.sh build|load|secrets|deploy|wait|run|status|forward|uninstall

  build      build the images of the selected adapter (+ mediation-core and the UI)
  load       load them into Minikube
  secrets    create the throwaway Secrets and certificates (never overwrites; development only)
  deploy     helm upgrade --install with the local values
  wait       wait for every Deployment of the release to roll out
  run        build, load, secrets, deploy, wait, then forward (until Ctrl-C; KUBERNETES_FORWARD=false skips)
  status     show the release's pods, Services and PVCs
  forward    port-forward the UI, BFF and the adapter on the Compose stack's host ports (Ctrl-C stops)
  uninstall  helm uninstall; set KUBERNETES_PURGE=true to also delete the PVC, Secrets and namespace

Environment:
  MINIKUBE_PROFILE          Minikube profile and kube context (default: minikube)
  KUBERNETES_NAMESPACE      Helm namespace (default: ioc-enforcement)
  KUBERNETES_RELEASE        Helm release (default: ep)
  KUBERNETES_VALUES         Optional values file applied last
  KUBERNETES_ADAPTER        envoy (default) or shadi
  KUBERNETES_ENVOY_CONFIG   Envoy bootstrap (default: deployments/local/minikube/envoy.yaml)
  KUBERNETES_SIDECAR_SPEC   Mediation routes (default: deployments/local/minikube/sidecar-spec.yaml)
  KUBERNETES_SHADI_CONFIG   SHADi host registry JSON (default: the chart's examples/shadi-hosts.json)
  KUBERNETES_DEV_CERT_DIR   Where `secrets` writes certificates (default: deployments/local/minikube/.certs)
  KUBERNETES_WAIT_TIMEOUT   Rollout timeout (default: 180s)
  KUBERNETES_FORWARD        run: keep port-forwards open after the rollout (default: true)
  ENFORCEMENT_PLATFORM      Build architecture (default: this host's; same name as in the CF stack)
  GITHUB_TOKEN              Required by build for the private CF Go module
  FRONTEND_PORT BFF_HTTP_PORT ENVOY_HTTP_PORT ENVOY_OUTBOUND_HTTP_PORT ENVOY_ADMIN_PORT SHADI_VERIFIER_PORT
                            Host ports for `forward` (defaults match the CF stack: 9004 9005 9010 9011 9012 9013)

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
  printf 'proxy:\n  cfAddress: "%s"\n' "$address" > "$out"
  echo "$out"
}

# shadi.config as a values file, so a KUBERNETES_VALUES file can still override it.
shadi_config_values() {
  require_command python3
  local out; out="$(mktemp "${TMPDIR:-/tmp}/shadi-config.XXXXXX")"
  python3 -c 'import json, sys; print(json.dumps({"shadi": {"config": open(sys.argv[1]).read()}}))' "$SHADI_CONFIG" > "$out"
  echo "$out"
}

require_deployment_inputs() {
  if [[ -n "${VALUES}" ]]; then
    [[ -f "${VALUES}" ]] || { echo "KUBERNETES_VALUES does not exist: ${VALUES}" >&2; exit 2; }
  fi
  require_command helm
  chart_args=(-f "$LOCAL_VALUES" -f "$ADAPTER_VALUES")
  if [[ "$ADAPTER" == envoy ]]; then
    [[ -f "${ENVOY_CONFIG}" ]] || { echo "Envoy config does not exist: ${ENVOY_CONFIG}" >&2; exit 2; }
    [[ -f "${SIDECAR_SPEC}" ]] || { echo "sidecar spec does not exist: ${SIDECAR_SPEC}" >&2; exit 2; }
  else
    [[ -f "${SHADI_CONFIG}" ]] || { echo "SHADi config does not exist: ${SHADI_CONFIG}" >&2; exit 2; }
    [[ -n "${shadi_values:-}" ]] || shadi_values="$(shadi_config_values)"
    chart_args+=(-f "$shadi_values")
  fi
  cf_values="$(cf_address_values)"
  if [[ -n "$cf_values" ]]; then chart_args+=(-f "$cf_values"); fi
  trap 'rm -f "${shadi_values:-}" "${cf_values:-}"' EXIT
  if [[ -n "${VALUES}" ]]; then chart_args+=(-f "$VALUES"); fi
  chart_args+=(--set "adapter=$ADAPTER")
  if [[ "$ADAPTER" == envoy ]]; then
    chart_args+=(--set-file "proxy.envoyConfig=$ENVOY_CONFIG" --set-file "proxy.sidecarSpec=$SIDECAR_SPEC")
  fi
  # Validate required configuration before any build, image load or cluster change.
  helm template "$RELEASE" "$CHART" "${chart_args[@]}" >/dev/null
}

build_images() {
  require_command docker
  [[ -n "${GITHUB_TOKEN:-}" ]] || { echo "export GITHUB_TOKEN with private CF module read access" >&2; exit 2; }
  local arch; arch="$(platform)"
  docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
    -f "${ROOT}/deployments/docker/Dockerfile.ioc-mediation-core" \
    -t "$(image_ref mediationCore)" "${ROOT}"
  if [[ "$ADAPTER" == shadi ]]; then
    docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
      -f "$ROOT/deployments/docker/Dockerfile.ioc-shadi-verifier" -t "$(image_ref shadi)" "$ROOT"
  else
    # The Go plugin the sidecar installs must match Envoy's architecture.
    docker build --platform "$arch" --secret id=github_token,env=GITHUB_TOKEN \
      -f "${ROOT}/deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar" \
      -t "$(image_ref sidecar)" "${ROOT}"
    docker build --platform "$arch" -f "${ROOT}/deployments/docker/Dockerfile.traceparent-wasm" \
      -t "$(image_ref wasm)" "${ROOT}"
  fi
  docker build --platform "$arch" -f "$ROOT/deployments/docker/Dockerfile.enforcement-proxy-frontend" \
    -t "$(image_ref frontend)" "$ROOT/frontend"
}

load_images() {
  require_profile
  images=("$(image_ref mediationCore)" "$(image_ref frontend)")
  if [[ "$ADAPTER" == shadi ]]; then images+=("$(image_ref shadi)"); else images+=("$(image_ref sidecar)" "$(image_ref wasm)"); fi
  minikube image load -p "$PROFILE" --overwrite=true "${images[@]}"
}

# Throwaway CA and leaf certificates under $CERT_DIR; existing files are reused, never overwritten.
ensure_ca() {
  mkdir -p "$CERT_DIR"
  if [[ ! -e "$CERT_DIR/ca.crt" ]]; then
    openssl req -x509 -newkey rsa:2048 -nodes -days "${CERT_DAYS:-30}" -subj "/CN=ioc-dev-ca" \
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
  require_command openssl
  require_command kubectl
  require_profile
  local fn; fn="$(fullname)"
  ensure_ca
  kubectl --context "$PROFILE" create namespace "$NAMESPACE" --dry-run=client -o yaml \
    | kubectl --context "$PROFILE" apply -f - >/dev/null
  # Journal: server name journal.internal; the client URI SAN is the chart's journal.writerIdentities default.
  issue_cert journal-server "DNS:journal.internal" serverAuth
  issue_cert journal-client "URI:${JOURNAL_CLIENT_URI:-spiffe://ioc.example/enforcement-proxy}" clientAuth
  tls_secret "${fn}-journal-server" journal-server
  tls_secret "${fn}-journal-client" journal-client
  if ! kubectl --context "$PROFILE" -n "$NAMESPACE" get secret "${fn}-database" >/dev/null 2>&1; then
    kubectl --context "$PROFILE" -n "$NAMESPACE" create secret generic "${fn}-database" \
      --from-literal=password="$(openssl rand -hex 16)"
  else
    echo "secret exists, left unchanged: ${fn}-database"
  fi
  if [[ "$ADAPTER" == shadi ]]; then
    local svc="${fn}-shadi"
    issue_cert shadi-server "DNS:${svc},DNS:${svc}.${NAMESPACE},DNS:${svc}.${NAMESPACE}.svc,DNS:${svc}.${NAMESPACE}.svc.cluster.local,DNS:localhost,IP:127.0.0.1" serverAuth
    tls_secret "${fn}-shadi-server" shadi-server
    # One client certificate per registered host, named after its URI's last path segment.
    local uri
    while read -r uri; do
      [[ -n "$uri" ]] && issue_cert "$(basename "$uri")" "URI:${uri}" clientAuth
    done < <(grep -o 'spiffe://[^"]*' "$SHADI_CONFIG" | sort -u)
    echo "host client certificates and ca.crt are in ${CERT_DIR}"
  fi
}

deploy_chart() {
  require_deployment_inputs
  helm upgrade --install "${RELEASE}" "${CHART}" \
    --kube-context "${PROFILE}" \
    --namespace "${NAMESPACE}" --create-namespace \
    "${chart_args[@]}"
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
  require_command kubectl
  local fn k; fn="$(fullname)"
  k=(kubectl --context "${PROFILE}" -n "${NAMESPACE}" port-forward --address 127.0.0.1)
  trap 'kill $(jobs -p) 2>/dev/null || true' EXIT INT TERM
  "${k[@]}" "svc/${fn}-frontend" "${FRONTEND_PORT}:80" &
  "${k[@]}" "svc/${fn}-mediation-core" "${BFF_HTTP_PORT}:8082" &
  if [[ "$ADAPTER" == shadi ]]; then
    "${k[@]}" "svc/${fn}-shadi" "${SHADI_VERIFIER_PORT}:8443" &
  else
    "${k[@]}" "deploy/${fn}-proxy" "${ENVOY_HTTP_PORT}:18080" "${ENVOY_OUTBOUND_HTTP_PORT}:18081" "${ENVOY_ADMIN_PORT}:19000" &
  fi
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
  build) build_images ;;
  load) load_images ;;
  secrets) create_secrets ;;
  deploy) deploy_chart ;;
  wait) wait_for_release ;;
  run)
    require_deployment_inputs; build_images; load_images; create_secrets; deploy_chart; wait_for_release
    # Leave the ports open for the user; KUBERNETES_FORWARD=false ends after the rollout instead.
    if [[ "${KUBERNETES_FORWARD:-true}" == true ]]; then forward_ports; fi ;;
  status) show_status ;;
  forward) forward_ports ;;
  uninstall) uninstall_release ;;
  -h|--help|help) usage ;;
  *) usage >&2; exit 2 ;;
esac
