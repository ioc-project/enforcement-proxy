#!/bin/sh
set -eu
# Collector creates the native trace table; only our private DB is addressed.
attempt=0
until clickhouse-client --host clickhouse-server --user admin --password probe-local-only \
    --query 'EXISTS TABLE default.otel_traces' 2>/dev/null | grep -qx 1; do
    attempt=$((attempt + 1))
    [ "$attempt" -lt 60 ] || { echo 'collector trace table readiness timed out' >&2; exit 1; }
    sleep 1
done
clickhouse-client --host clickhouse-server --user admin --password probe-local-only --multiquery --query "
ALTER TABLE default.otel_traces ADD COLUMN IF NOT EXISTS session_id String MATERIALIZED SpanAttributes['session.id'];
ALTER TABLE default.otel_traces ADD COLUMN IF NOT EXISTS application_id String MATERIALIZED SpanAttributes['application_id'];
ALTER TABLE default.otel_traces ADD COLUMN IF NOT EXISTS agent_id String MATERIALIZED SpanAttributes['agent_id'];"
