-- Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
-- SPDX-License-Identifier: Apache-2.0

-- Collector 0.121 stores the native Observe event name in LogAttributes.
-- Published OXP topology queries read EventName. Derive it without changing
-- telemetry or requiring application/SDK instrumentation changes.
ALTER TABLE default.otel_logs
    ADD COLUMN IF NOT EXISTS EventName String
    MATERIALIZED LogAttributes['event.name'];
