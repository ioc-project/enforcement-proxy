/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import type {
  V1AuditFlowSummary,
  V1AuditFlowConnection,
  V1AuditFlowOutcomeCounts,
  V1ListAuditFlowFiltersResponse,
} from "@/api/generated/proxy/audit_flow_service.api";
export type AuditFlowSummary = V1AuditFlowSummary;
export type AuditFlowConnection = V1AuditFlowConnection;
export type AuditFlowOutcomeCounts = V1AuditFlowOutcomeCounts;
export type AuditFlowFilters = V1ListAuditFlowFiltersResponse;
export type AuditFlowSelection = {
  search?: string;
  sourceAgentId?: string;
  destinationAgentId?: string;
  protocol?: string;
  masId?: string;
  outcome?: string;
  disposition?: string;
};
export const FLOW_PAGE_SIZES = [5, 10, 25, 50];
export function flowPage(value: string | null) {
  const page = Number(value);
  return Number.isSafeInteger(page) && page > 0 ? page : 1;
}
export function flowPageSize(value: string | null, fallback = 5) {
  const size = Number(value);
  return FLOW_PAGE_SIZES.includes(size) ? size : fallback;
}
