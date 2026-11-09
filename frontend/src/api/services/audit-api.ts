/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import * as AuditClient from "@/api/generated/proxy/audit_service.api";
import { API_BASE_URL, apiError } from "@/lib/api";

export const AuditAPI = new AuditClient.Api<unknown>({ baseURL: API_BASE_URL });
AuditAPI.instance.interceptors.response.use(
  (response) => response,
  (error) => Promise.reject(apiError(error)),
);

export const auditService = {
  list: AuditAPI.v1.auditServiceListAuditRecords,
  filters: AuditAPI.v1.auditServiceListAuditFilters,
  get: AuditAPI.v1.auditServiceGetAuditRecord,
};
