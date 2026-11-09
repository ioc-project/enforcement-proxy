#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Shared CF/OXP startup; callers supply their owned Compose context.

wait_until() {
  local label="$1" deadline=$((SECONDS + ${DEMO_WAIT_TIMEOUT:-180})); shift
  until "$@" >/dev/null 2>&1; do
    [[ "$SECONDS" -lt "$deadline" ]] || { echo "Timed out waiting for $label" >&2; return 1; }
    sleep 2
  done
}
http_from_oxp() { compose exec -T oxp-api python -c "import urllib.request; urllib.request.urlopen('$1', timeout=4)"; }
reload_cfn() { compose restart ioc-scale-cfn-svc; compose up -d --wait --no-deps ioc-scale-cfn-svc; }
bind_workspace() {
  local changed
  changed="$("$python" "$demo_root/bootstrap/bootstrap.py" bind --config "$demo_root/config/bootstrap.json" --mgmt "$mgmt_url" --cfn-name "$cfn_name")"
  [[ "$changed" != bound ]] || reload_cfn
}
up_platform() {
  compose up -d --wait ioc-scale-db
  compose exec -T ioc-scale-db sh -ec '
    if ! psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT 1 FROM pg_database WHERE datname = '\''cfn_audit'\''" | grep -q 1; then
      psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "CREATE DATABASE cfn_audit"
    fi'
  compose up -d --no-build --wait ioc-scale-cfn-svc oxp-api otel-collector
  compose run --rm -T oxp-clickhouse-init
  wait_until 'OXP API' http_from_oxp 'http://127.0.0.1:8000/api/v1/sessions/?limit=1'
  compose exec -T clickhouse-server sh -ec 'clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --multiquery' < "$demo_root/config/telemetry/otel-logs-compat.sql"
  compose up -d --no-build ioc-scale-cf-mgmt-plane-ui norm embedding mce grouping hierarchical-grouping analysis decision-block stateful-eval
  compose up -d --no-build oxp-rabbitmq-init
  compose up -d --no-build --wait ioc-scale-cf-mgmt-plane-ui
  bind_workspace
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  set -Eeuo pipefail
  [[ "$#" -gt 0 ]] || { echo 'Supply the owned Compose command' >&2; exit 2; }
  python="${PYTHON:-python3}"
  demo_root="${DEMO_ROOT:?set the NOA demo directory}"
  mgmt_url="${DEMO_MGMT_URL:?set the owned management endpoint}"
  cfn_name="${CFN_NAME:-}"
  compose_command=("$@")
  compose() {
    local args=("$@")
    if [[ "${1:-}" == up && " $* " == *' --wait '* ]]; then
      args=(up --wait-timeout "${DEMO_WAIT_TIMEOUT:-180}" "${args[@]:1}")
    fi
    "${compose_command[@]}" "${args[@]}"
  }
  up_platform
fi
