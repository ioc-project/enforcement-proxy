#!/bin/sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

set -eu

admin() {
    rabbitmqadmin \
        -H "$RABBITMQ_HOST" \
        -P "$RABBITMQ_MANAGEMENT_PORT" \
        -u "$RABBITMQ_USER" \
        -p "$RABBITMQ_PASSWORD" \
        "$@"
}

# Match the durable declarations made by ClickHouse and norm. Do not wait for
# workers: this also runs locally in the broker's postStart hook, before its
# Service becomes ready. A completed one-shot Job cannot repair a broker restart.
attempt=1
until admin declare exchange name=claris type=direct durable=true auto_delete=false >/dev/null 2>&1 \
    && admin declare queue name=new_session_in durable=true auto_delete=false >/dev/null 2>&1 \
    && admin declare binding source=claris destination_type=queue \
        destination=new_session_in routing_key=new_session_in >/dev/null 2>&1; do
    if [ "$attempt" -eq 180 ]; then
        echo "Timed out initializing the ClickHouse RabbitMQ bridge" >&2
        exit 1
    fi
    attempt=$((attempt + 1))
    sleep 2
done

echo "RabbitMQ bridge binding initialized"
