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

export function observationLabel(record: AuditRecord): string {
  if (record.authorization) return "Sender authorization";
  if (record.responseObservation && hasAppliedOutcome(record))
    return "Sender enforcement";
  if (record.responseObservation)
    return record.responseObservation.errorCode
      ? "Sender error"
      : "Sender reply";
  return "Mediation";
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
    !!record.appliedOutcome &&
    record.appliedOutcome !== "APPLIED_OUTCOME_UNSPECIFIED"
  );
}
