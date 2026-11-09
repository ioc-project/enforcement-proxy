/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useQuery } from "@tanstack/react-query";
import {
  auditFlowService,
  flowSelectionQuery,
} from "@/api/services/audit-flow-api";
import type { AuditFlowSelection } from "@/types/api/audit-flow";
import { formatCount } from "@/types/api/audit";
import { pollingInterval, POLLING_RETRY_COUNT } from "@/queries/polling";
const retry = (count: number, error: Error) =>
  (error as Error & { status?: number }).status !== 404 &&
  count < POLLING_RETRY_COUNT;
export function useAuditFlows(
  selection: AuditFlowSelection,
  page: number,
  pageSize: number,
) {
  return useQuery({
    queryKey: ["audit-flows", selection, page, pageSize],
    queryFn: async () => {
      const { data } = await auditFlowService.list({
        ...flowSelectionQuery(selection),
        pageSize,
        pageToken: page > 1 ? String((page - 1) * pageSize) : undefined,
      });
      return {
        flows: data.flows ?? [],
        total: formatCount(data.totalSize),
        nextPageToken: data.nextPageToken,
      };
    },
    retry,
    refetchInterval: pollingInterval(1_000),
    refetchOnWindowFocus: false,
  });
}
export function useAuditFlowFilters(selection: AuditFlowSelection = {}) {
  const query = flowSelectionQuery(selection);
  return useQuery({
    queryKey: ["audit-flow-filters", query],
    queryFn: async () => (await auditFlowService.filters(query)).data,
    retry,
    refetchInterval: pollingInterval(30_000),
    refetchOnWindowFocus: false,
  });
}
export function useAuditFlowDetail(id?: string) {
  return useQuery({
    queryKey: ["audit-flow", id],
    queryFn: async () =>
      (await auditFlowService.detail(encodeURIComponent(id!))).data,
    enabled: Boolean(id),
    retry,
    refetchOnWindowFocus: false,
  });
}
export function useAuditFlowRecords(
  id: string | undefined,
  page: number,
  pageSize: number,
  enabled = true,
) {
  return useQuery({
    queryKey: ["audit-flow-records", id, page, pageSize],
    queryFn: async () => {
      const { data } = await auditFlowService.records(encodeURIComponent(id!), {
        pageSize,
        pageToken: page > 1 ? String((page - 1) * pageSize) : undefined,
      });
      return {
        records: data.records ?? [],
        total: formatCount(data.totalSize),
        nextPageToken: data.nextPageToken,
      };
    },
    enabled: Boolean(id) && enabled,
    retry,
    refetchOnWindowFocus: false,
  });
}
