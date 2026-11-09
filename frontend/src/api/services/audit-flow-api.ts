/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import * as Client from "@/api/generated/proxy/audit_flow_service.api";
import { API_BASE_URL, apiError } from "@/lib/api";
import type { AuditFlowSelection } from "@/types/api/audit-flow";
const api = new Client.Api<unknown>({ baseURL: API_BASE_URL });
api.instance.interceptors.response.use(
  (response) => response,
  (error) => Promise.reject(apiError(error)),
);
export const auditFlowService = {
  list: api.v1.auditFlowServiceListAuditFlows,
  filters: api.v1.auditFlowServiceListAuditFlowFilters,
  detail: api.v1.auditFlowServiceGetAuditFlowDetail,
  records: api.v1.auditFlowServiceListAuditFlowRecords,
};
export function flowSelectionQuery(selection: AuditFlowSelection) {
  const outcome = Object.values(Client.V1AppliedOutcome).find(
    (value) =>
      value === selection.outcome ||
      value.replace("APPLIED_OUTCOME_", "").toLowerCase() === selection.outcome,
  );
  const disposition = Object.values(Client.V1DispositionAction).find(
    (value) =>
      value === selection.disposition ||
      value.replace("DISPOSITION_ACTION_", "").toLowerCase() ===
        selection.disposition,
  );
  return {
    "selection.search": selection.search || undefined,
    "selection.sourceAgentId": selection.sourceAgentId || undefined,
    "selection.destinationAgentId": selection.destinationAgentId || undefined,
    "selection.protocol": selection.protocol || undefined,
    "selection.masId": selection.masId || undefined,
    "selection.outcome": outcome,
    "selection.disposition": disposition,
    "selection.unspecifiedDispositionOnly":
      selection.disposition === "unspecified" || undefined,
    "selection.unspecifiedOutcomeOnly":
      selection.outcome === "unspecified" || undefined,
  };
}
