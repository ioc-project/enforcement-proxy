export type AskInput = { question: string; thread_id: string };
export type Result = {
  final_answer: string;
  session_id?: string | null;
  messages?: unknown[];
  communication_chain?: unknown[];
};
export type AuditRecord = {
  auditRecordId: string;
  recordedAt: string;
  sourceAgentId: string;
  destinationAgentId: string;
  appliedOutcome?: string;
  upstreamInvocation?: string;
  authorization?: Record<string, unknown>;
  responseObservation?: Record<string, unknown>;
  traceId: string;
  returnedDisposition?: string;
  degradationReason?: string;
  submittedForm?: { body?: string; truncated?: boolean; redacted?: boolean };
};
export type Evidence = {
  records: AuditRecord[];
  executions: number | null;
  adapter?: string;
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
  if (!response.ok)
    throw new Error(`NOA application unavailable (HTTP ${response.status})`);
  if (typeof result.final_answer !== "string")
    throw new Error(`Invalid response (HTTP ${response.status})`);
  return result;
}
async function read(path: string) {
  const response = await fetch(path);
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return response.json();
}
export async function getEvidence(): Promise<Evidence> {
  const [audit, stats, config] = await Promise.allSettled([
    read("/audit/v1/audit-records?pageSize=100"),
    read("/stats"),
    read("/config"),
  ]);
  return {
    records:
      audit.status === "fulfilled"
        ? ((audit.value.records ?? []) as AuditRecord[]).filter(
            (record) => record.sourceAgentId === "noa-moderator" && record.destinationAgentId === "noa-schedule-agent",
          )
        : [],
    executions:
      stats.status === "fulfilled" && Number.isFinite(stats.value.schedule_agent_executions)
        ? stats.value.schedule_agent_executions : null,
    adapter: config.status === "fulfilled" ? config.value.adapter : undefined,
    error:
      audit.status === "rejected"
        ? "Audit service unavailable. Evidence could not be loaded."
        : undefined,
  };
}
