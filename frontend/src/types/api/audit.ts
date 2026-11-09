/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import type {
  V1AuditRecord,
  V1AuditFilters,
  V1DispositionAction,
  V1AppliedOutcome,
} from "@/api/generated/proxy/audit_service.api";

export type AuditRecord = V1AuditRecord;
export type AuditFilters = V1AuditFilters;
export type Disposition = V1DispositionAction;
export type Outcome = V1AppliedOutcome;
export type AuditQuery = {
  page: number;
  pageSize: number;
  search?: string;
  traceId?: string;
  spanId?: string;
  authorizationRecordId?: string;
  sourceAgentId?: string;
  destinationAgentId?: string;
  disposition?: string;
  outcome?: string;
};

export type RequestStatus = {
  isObservation: boolean;
  isDecision: boolean;
  applicationObserved: boolean;
  authorizationRecordId?: string;
  statusCode?: number;
  latencyMs?: string;
};

export function requestStatus(record: AuditRecord): RequestStatus {
  const response = record.middlewareResponseObservation;
  return {
    isObservation: Boolean(
      record.authorization ||
      record.responseObservation ||
      record.middlewareAuthorization ||
      response,
    ),
    isDecision: !response && !record.responseObservation,
    applicationObserved: hasAppliedOutcome(record),
    authorizationRecordId:
      response?.authorizationRecordId ||
      record.responseObservation?.authorizationRecordId,
    statusCode: response?.statusCode || undefined,
    latencyMs:
      response?.latencyMs ??
      record.middlewareAuthorization?.latencyMs ??
      record.responseObservation?.latencyMs ??
      record.authorization?.latencyMs,
  };
}

export function observationLabel(record: AuditRecord): string {
  if (record.middlewareAuthorization) return "OpenShell request authorization";
  if (record.middlewareResponseObservation)
    return "OpenShell response observation";
  if (record.authorization) return "Sender authorization";
  if (record.responseObservation && hasAppliedOutcome(record))
    return "Sender enforcement";
  if (record.responseObservation)
    return record.responseObservation.errorCode
      ? "Sender error"
      : "Sender reply";
  return "Mediation";
}

export function isObservation(record: AuditRecord): boolean {
  return requestStatus(record).isObservation;
}

export function isResponseObservation(record: AuditRecord): boolean {
  return Boolean(
    record.middlewareResponseObservation ||
    (record.responseObservation && !requestStatus(record).applicationObserved),
  );
}

export function middlewareTarget(record: AuditRecord): string {
  const context =
    record.middlewareAuthorization?.context ||
    record.middlewareResponseObservation?.context;
  if (!context) return "";
  const host =
    context.host?.includes(":") && !context.host.startsWith("[")
      ? `[${context.host}]`
      : context.host || "";
  const port = context.port ? `:${context.port}` : "";
  const scheme = context.scheme ? `${context.scheme}://` : "";
  return `${context.method || ""} ${scheme}${host}${port}${context.path || ""}`.trim();
}

export function middlewareSummary(record: AuditRecord): string {
  if (!record.middlewareAuthorization && !record.middlewareResponseObservation)
    return "";
  const status = requestStatus(record);
  return [
    status.statusCode ? `HTTP ${status.statusCode}` : "",
    status.latencyMs !== undefined ? `${status.latencyMs} ms` : "",
  ]
    .filter(Boolean)
    .join(" / ");
}

export function enumLabel(value?: string): string {
  if (!value) return "Not available";
  return value
    .replace(
      /^(DISPOSITION_ACTION|APPLIED_OUTCOME|UPSTREAM_INVOCATION_STATE)_/,
      "",
    )
    .replace(/_/g, " ");
}

export function formatTimestamp(value?: string): string {
  if (!value) return "Not available";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}

export function formatCount(value?: string): number {
  const number = Number(value ?? 0);
  return Number.isFinite(number) ? number : 0;
}

export function hasAppliedOutcome(record: AuditRecord): boolean {
  return (
    !record.middlewareAuthorization &&
    !record.middlewareResponseObservation &&
    !!record.appliedOutcome &&
    record.appliedOutcome !== "APPLIED_OUTCOME_UNSPECIFIED"
  );
}
