#!/usr/bin/env bash
# Lifecycle entry point for the isolated Kubernetes NOA demo.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DEMO_DIR="${ROOT_DIR}/demos/mini-kube/noa"
LINUX_DIR="${NOA_K8S_LINUX_DIR:-${ROOT_DIR}/integration-results/noa-mini-kube-build}"
LLM_ENV="${NOA_K8S_LLM_ENV:-${DEMO_DIR}/config/.env}"
PYTHON_BIN="${PYTHON:-python3}"

usage() {
  printf '%s\n' \
    'Usage: bash scripts/demos/run-noa-mini-kube.sh [run|up|build|cluster-up|verify|smoke|status|logs|template|port-forward|doctor]' \
    '' \
    'run           Build, start Minikube, deploy, verify and open local port-forwards.' \
    'up            Build, start Minikube and deploy without running the full verification.' \
    'build         Build the current-checkout Linux proxy/operator/mediation-core artifacts.' \
    'cluster-up    Start the isolated Minikube profile without changing your active context.' \
    'verify/smoke  Verify the deployed NOA enforcement flow.' \
    'status/logs   Inspect only the demo workloads and operator.' \
    'template      Render public demo infrastructure manifests without applying them.' \
    'port-forward  Open chat/explorer locally; Ctrl-C stops only these port-forwards.' \
    '' \
    'Configuration: copy demos/mini-kube/noa/config/.env.sample to demos/mini-kube/noa/config/.env and set the LLM settings.' \
    'Overrides: NOA_K8S_LLM_ENV, NOA_K8S_LINUX_DIR, NOA_K8S_PROFILE=ioc-noa-<session>, PYTHON.' \
    'Protected moderator: NOA_K8S_PROTECTED_LOCAL=true; qualify admitted Pods before approve-local.' \
    'Envoy journal mTLS: NOA_K8S_JOURNAL_TLS=true requires existing per-writer/server Secrets.' \
    'Both adapters: DEMO_ADAPTER=envoy|shadi; DEMO_BOOTSTRAP=yes|no and DEMO_MAS_ID for attach.' \
    'Actions also include images, register-ce, attach, cf-stop, cf-start, reset, down, test, approve-local and revoke-local.' \
    'down stops only NOA workloads; reset explicitly clears only audit records.'
}

if [[ $# -gt 1 ]]; then
  usage >&2
  exit 2
fi
ACTION="${1:-run}"
case "${ACTION}" in
  -h|--help|help) usage; exit 0 ;;
  run|up|build|cluster-up|verify|smoke|status|logs|template|port-forward|doctor|images|register-ce|attach|down|cf-stop|cf-start|reset|execution-containers|test|approve-local|revoke-local) ;;
  *) usage >&2; exit 2 ;;
esac

command -v "${PYTHON_BIN}" >/dev/null 2>&1 || { echo 'Python is required' >&2; exit 1; }
"${PYTHON_BIN}" -c 'import yaml' >/dev/null 2>&1 || {
  echo "PyYAML is required: ${PYTHON_BIN} -m pip install -r ${ROOT_DIR}/demos/docker-compose/noa/envoy-setup/requirements.txt" >&2
  exit 1
}
# Resolve relative overrides from the caller before changing to the repository.
[[ "${LINUX_DIR}" == /* ]] || LINUX_DIR="${PWD}/${LINUX_DIR}"
[[ "${LLM_ENV}" == /* ]] || LLM_ENV="${PWD}/${LLM_ENV}"
cd "${ROOT_DIR}"
export NOA_K8S_LLM_ENV="${LLM_ENV}"

driver() { "${PYTHON_BIN}" "${DEMO_DIR}/runtime/run.py" "$@"; }
start() {
  driver prepare --linux-dir "${LINUX_DIR}" --llm-env "${LLM_ENV}"
  driver cluster-up
  driver up --linux-dir "${LINUX_DIR}" --llm-env "${LLM_ENV}"
}

case "${ACTION}" in
  run)
    start
    if [[ "$("${PYTHON_BIN}" -c 'import sys; sys.path.insert(0, sys.argv[1]); import settings, protected; print(str(protected.enabled(settings.environment())).lower())' "${DEMO_DIR}/runtime")" == true ]]; then
      echo 'Protected Pods deployed without local grants. Qualify CNI/network/TLS, then run approve-local and verify.'
    else
      if [[ "${DEMO_BOOTSTRAP:-yes}" == yes ]]; then driver verify; fi
      driver serve
    fi
    ;;
  up) start ;;
  build) driver build --linux-dir "${LINUX_DIR}" ;;
  port-forward) driver serve ;;
  smoke) driver verify ;;
  doctor) driver doctor --llm-env "${LLM_ENV}" ;;
  *) driver "${ACTION}" ;;
esac
