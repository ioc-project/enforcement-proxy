/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

export const PATHS = {
  dashboard: "/",
  auditRecords: "/audit-records",
  auditRecordDetail: "/audit-records/:auditRecordId",
  auditFlows: "/audit-flows",
  auditFlowDetail: "/audit-flows/:traceId",
  settings: "/settings",
} as const;

export function auditRecordPath(id: string) {
  return `/audit-records/${encodeURIComponent(id)}`;
}

export function auditFlowPath(id: string) {
  return `/audit-flows/${encodeURIComponent(id)}`;
}

export function auditFlowIdFromPath(pathname: string) {
  const segment = pathname.slice(PATHS.auditFlows.length + 1);
  // React Router's params replace decoded '%2F' with '/', losing opaque IDs
  // that contain that literal sequence. Decode the original URL exactly once.
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}
