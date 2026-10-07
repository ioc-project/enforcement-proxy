export type AskInput = { question: string; thread_id: string };
export type Adapter = 'envoy' | 'shadi' | 'unknown';
export async function getAdapter(): Promise<Adapter> {
  try {
    const response = await fetch('/healthz');
    if (!response.ok) return 'unknown';
    const health = await response.json();
    return health?.ready === true && (health.adapter === 'envoy' || health.adapter === 'shadi')
      ? health.adapter : 'unknown';
  } catch {
    return 'unknown';
  }
}
export type Result = {
  outcome: string;
  reason?: string;
  result?: string;
  thread_id?: string;
};
export type AuditRecord = {
  auditRecordId: string;
  recordedAt: string;
  sourceAgentId: string;
  destinationAgentId: string;
  appliedOutcome: string;
  upstreamInvocation: string;
  traceId: string;
  returnedDisposition?: string;
  degradationReason?: string;
  submittedForm?: { body?: string; truncated?: boolean; redacted?: boolean };
};
export type Evidence = {
  records: AuditRecord[];
  attempts: number | null;
  error?: string;
};
export async function askNOA(input: AskInput): Promise<Result> {
  const response = await fetch("/api/ask", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
  if (!response.headers.get("content-type")?.includes("application/json"))
    throw new Error(`Request unavailable (HTTP ${response.status})`);
  const result = (await response.json()) as Result;
  if (!result.outcome)
    throw new Error(`Invalid response (HTTP ${response.status})`);
  return result;
}
async function read(path: string) {
  const response = await fetch(path);
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return response.json();
}
export async function getEvidence(): Promise<Evidence> {
  const [audit, stats] = await Promise.allSettled([
    read("/audit/v1/audit-records?pageSize=100"),
    read("/stats"),
  ]);
  return {
    records:
      audit.status === "fulfilled"
        ? ((audit.value.records ?? []) as AuditRecord[]).filter(
            (record) => record.sourceAgentId === "acme/noa/caller",
          )
        : [],
    attempts:
      stats.status === "fulfilled" ? Number(stats.value.http_attempts) : null,
    error:
      audit.status === "rejected"
        ? "Audit service unavailable. Evidence could not be loaded."
        : undefined,
  };
}
