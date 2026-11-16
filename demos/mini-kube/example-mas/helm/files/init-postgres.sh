#!/bin/sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Both the Job and dependent pod init containers use the same bounded gate.
set -eu
attempt=1
until pg_isready -h "$PGHOST" -U "$PGUSER" -d ioc-scale-db >/dev/null 2>&1; do
    [ "$attempt" -lt 180 ] || { echo 'PostgreSQL readiness timed out' >&2; exit 1; }
    attempt=$((attempt + 1))
    sleep 2
done
for database in cfn_mgmt cfn_audit cognition_store; do
    attempt=1
    until [ "$(psql -X -v ON_ERROR_STOP=1 -d ioc-scale-db -tAc "SELECT 1 FROM pg_database WHERE datname = '$database'" 2>/dev/null)" = 1 ]; do
        if [ "${1:-create}" = create ]; then
            psql -X -v ON_ERROR_STOP=1 -d ioc-scale-db -c "CREATE DATABASE $database"
        fi
        [ "$attempt" -lt 180 ] || { echo "Database $database readiness timed out" >&2; exit 1; }
        attempt=$((attempt + 1))
        sleep 2
    done
done
