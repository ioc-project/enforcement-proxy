/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import type { V1GetMetricsResponse } from "@/api/generated/proxy/metrics_service.api";
import { formatCount } from "@/types/api/audit";

export function normalizeMetrics(value: V1GetMetricsResponse) {
  const counts = (items?: { value?: string; count?: string }[]) =>
    (items ?? []).map((item) => ({
      value: item.value || "unspecified",
      count: formatCount(item.count),
    }));
  return {
    window: value.window || "24h",
    generatedAt: value.generatedAt,
    observedRecords: formatCount(value.observedRecords),
    outcomes: counts(value.outcomes),
    dispositions: counts(value.dispositions),
    upstreamInvocations: counts(value.upstreamInvocations),
    protocols: counts(value.protocols),
    timeline: (value.timeline ?? []).map((point) => ({
      start: point.start || "",
      count: formatCount(point.count),
    })),
  };
}

export type Metrics = ReturnType<typeof normalizeMetrics>;
