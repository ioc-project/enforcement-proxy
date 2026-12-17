#!/bin/sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

set -eu

sleep "${SCOPE_INIT_DELAY_SECONDS:-5}"

attempt=1
while [ "$attempt" -le 180 ]; do
    if [ "$(clickhouse-client \
        --host "$CLICKHOUSE_HOST" \
        --port "$CLICKHOUSE_NATIVE_PORT" \
        --user "$CLICKHOUSE_USERNAME" \
        --password "$CLICKHOUSE_PASSWORD" \
        --query "EXISTS TABLE default.otel_traces" 2>/dev/null || true)" = "1" ]; then
        break
    fi

    if [ "$attempt" -eq 180 ]; then
        echo "Timed out waiting for default.otel_traces" >&2
        exit 1
    fi

    attempt=$((attempt + 1))
    sleep 2
done

# Kubernetes starts independent resources concurrently. The broker may still be
# initializing when ClickHouse is ready; retry the idempotent bridge SQL too.
attempt=1
until clickhouse-client \
    --host "$CLICKHOUSE_HOST" \
    --port "$CLICKHOUSE_NATIVE_PORT" \
    --user "$CLICKHOUSE_USERNAME" \
    --password "$CLICKHOUSE_PASSWORD" \
    --multiquery < /scripts/init-scope-clickhouse.sql; do
    if [ "$attempt" -ge 180 ]; then
        echo "Timed out initializing the ClickHouse-to-RabbitMQ bridge" >&2
        exit 1
    fi
    attempt=$((attempt + 1))
    sleep 2
done

echo "ClickHouse-to-RabbitMQ bridge initialized"
