#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Lifecycle entry point for the isolated Kubernetes NOA demo.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DEMO_DIR="${ROOT_DIR}/demos/mini-kube/noa"
LINUX_DIR="${NOA_K8S_LINUX_DIR:-${ROOT_DIR}/integration-results/noa-mini-kube-build}"
LLM_ENV="${NOA_K8S_LLM_ENV:-${DEMO_DIR}/config/.env}"
PYTHON_BIN="${PYTHON:-python3}"

usage() {
  printf '%s\n' \
    'Usage: bash scripts/demos/run-noa-mini-kube.sh [run|up|build|cluster-up|verify|mcp-verify|response-verify|smoke|status|logs|template|port-forward|doctor]' \
    '' \
    'run           Build, start Minikube, deploy, verify and open local port-forwards.' \
    'up            Build, start Minikube and deploy without running the full verification.' \
    'build         Build the current-checkout Linux proxy/operator artifacts.' \
    'cluster-up    Start the isolated Minikube profile without changing your active context.' \
    'verify/smoke  Verify the deployed NOA enforcement flow.' \
    'response-verify  Verify Envoy request/response gates; temporarily change and restore CE policy.' \
    'status/logs   Inspect only the demo workloads and operator.' \
    'template      Render public demo infrastructure manifests without applying them.' \
    'port-forward  Open chat locally; Ctrl-C stops only these port-forwards.' \
    '' \
    'Configuration: copy demos/mini-kube/noa/config/.env.sample to demos/mini-kube/noa/config/.env and set the LLM settings.' \
    'Overrides: NOA_K8S_LLM_ENV, NOA_K8S_LINUX_DIR, NOA_K8S_PROFILE=ioc-noa-<session>, PYTHON.' \
    'Adapters: DEMO_ADAPTER=envoy|shadi|openshell; DEMO_BOOTSTRAP=yes|no; attach requires DEMO_IDENTITY_FILE with complete canonical IDs.' \
    'Actions also include images, register-ce, attach, cf-stop, cf-start, reset, down, test.' \
    'down stops only NOA workloads; reset reports CFN audit ownership and preserves data.'
}

if [[ $# -gt 1 ]]; then
  usage >&2
  exit 2
fi
ACTION="${1:-run}"
case "${ACTION}" in
  -h|--help|help) usage; exit 0 ;;
  run|up|build|cluster-up|verify|mcp-verify|response-verify|smoke|status|logs|template|port-forward|doctor|images|register-ce|attach|down|cf-stop|cf-start|reset|execution-containers|test) ;;
  *) usage >&2; exit 2 ;;
esac

command -v "${PYTHON_BIN}" >/dev/null 2>&1 || { echo 'Python is required' >&2; exit 1; }
"${PYTHON_BIN}" -c 'import yaml' >/dev/null 2>&1 || {
  echo "PyYAML is required: ${PYTHON_BIN} -m pip install -r ${DEMO_DIR}/requirements.txt" >&2
  exit 1
}
# Resolve relative overrides from the caller before changing to the repository.
[[ "${LINUX_DIR}" == /* ]] || LINUX_DIR="${PWD}/${LINUX_DIR}"
[[ "${LLM_ENV}" == /* ]] || LLM_ENV="${PWD}/${LLM_ENV}"
cd "${ROOT_DIR}"
export NOA_K8S_LLM_ENV="${LLM_ENV}"
if [[ -n "${DEMO_IDENTITY_FILE:-}" ]]; then export ADAPTER_IDENTITY_CONFIG="${DEMO_IDENTITY_FILE}"; fi

driver() { "${PYTHON_BIN}" "${DEMO_DIR}/runtime/run.py" "$@"; }
start() {
  driver prepare --linux-dir "${LINUX_DIR}" --llm-env "${LLM_ENV}"
  driver cluster-up
  driver up --linux-dir "${LINUX_DIR}" --llm-env "${LLM_ENV}"
}

case "${ACTION}" in
  run)
    start
    if [[ "${DEMO_BOOTSTRAP:-yes}" == yes ]]; then driver verify; fi
    driver serve
    ;;
  up) start ;;
  build) driver build --linux-dir "${LINUX_DIR}" ;;
  port-forward) driver serve ;;
  smoke) driver verify ;;
  doctor) driver doctor --llm-env "${LLM_ENV}" ;;
  *) driver "${ACTION}" ;;
esac
