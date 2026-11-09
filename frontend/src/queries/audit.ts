/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useQuery } from "@tanstack/react-query";
import { auditService } from "@/api/services/audit-api";
import type { AuditQuery } from "@/types/api/audit";
import { formatCount } from "@/types/api/audit";
import { pollingInterval, POLLING_RETRY_COUNT } from "@/queries/polling";

export function useAuditRecords(query: AuditQuery, poll = true) {
  return useQuery({
    queryKey: ["audit-records", query],
    queryFn: async () => {
      const { data } = await auditService.list({
        pageSize: query.pageSize,
        pageToken:
          query.page > 1
            ? String((query.page - 1) * query.pageSize)
            : undefined,
        search: query.search || undefined,
        traceId: query.traceId || undefined,
        spanId: query.spanId || undefined,
        authorizationRecordId: query.authorizationRecordId || undefined,
        sourceAgentId: query.sourceAgentId || undefined,
        destinationAgentId: query.destinationAgentId || undefined,
        disposition:
          query.disposition && query.disposition !== "unspecified"
            ? (query.disposition as "DISPOSITION_ACTION_ALLOW")
            : undefined,
        unspecifiedDispositionOnly:
          query.disposition === "unspecified" || undefined,
        outcome: query.outcome
          ? (query.outcome as "APPLIED_OUTCOME_ALLOWED")
          : undefined,
      });
      return {
        records: data.records ?? [],
        nextPageToken: data.nextPageToken,
        total: formatCount(data.totalSize),
      };
    },
    retry: POLLING_RETRY_COUNT,
    retryDelay: 500,
    refetchInterval: poll ? pollingInterval(1_000) : false,
    refetchOnWindowFocus: false,
    placeholderData: (previous) => previous,
  });
}

export function useAuditFilters() {
  return useQuery({
    queryKey: ["audit-filters"],
    queryFn: async () => (await auditService.filters()).data,
    retry: POLLING_RETRY_COUNT,
    refetchInterval: pollingInterval(30_000),
    refetchOnWindowFocus: false,
  });
}

export function useAuditRecord(id?: string) {
  return useQuery({
    queryKey: ["audit-record", id],
    queryFn: async () => (await auditService.get(encodeURIComponent(id!))).data,
    enabled: Boolean(id),
    retry: (count, error) =>
      (error as Error & { status?: number }).status !== 404 && count < 2,
    refetchOnWindowFocus: false,
  });
}
