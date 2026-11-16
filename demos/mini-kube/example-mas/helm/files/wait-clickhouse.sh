#!/bin/sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

set -eu
query='SELECT 1'
if [ "${1:-ready}" = schema ]; then
    query="SELECT count() FROM system.columns WHERE database = 'default' AND table = 'otel_traces' AND name IN ('session_id', 'application_id', 'agent_id')"
fi
expected=1
[ "${1:-ready}" != schema ] || expected=3
attempt=1
until [ "$(clickhouse-client --host "$CLICKHOUSE_HOST" --port "$CLICKHOUSE_NATIVE_PORT" --user "$CLICKHOUSE_USERNAME" --password "$CLICKHOUSE_PASSWORD" --query "$query" 2>/dev/null || true)" = "$expected" ]; do
    [ "$attempt" -lt 180 ] || { echo "ClickHouse ${1:-ready} readiness timed out" >&2; exit 1; }
    attempt=$((attempt + 1))
    sleep 2
done
