export const PATHS = {
  dashboard: "/",
  auditRecords: "/audit-records",
  auditRecordDetail: "/audit-records/:auditRecordId",
} as const;

export function auditRecordPath(id: string) {
  return `/audit-records/${encodeURIComponent(id)}`;
}
