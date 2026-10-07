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
  sourceAgentId?: string;
  destinationAgentId?: string;
  disposition?: string;
  outcome?: string;
};

export function authorizationLabel(record: AuditRecord): string {
  return record.authorization?.point === "sender"
    ? "Sender authorization"
    : record.authorization?.point === "receiver"
      ? "Receiver authorization"
      : "Authorization";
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
