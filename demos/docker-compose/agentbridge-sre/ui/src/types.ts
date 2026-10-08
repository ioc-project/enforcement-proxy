export type Scenario = 'allow' | 'block' | 'degraded' | 'containment'

export interface ActionResult {
  outcome: 'ALLOWED' | 'BLOCKED' | 'DEGRADED' | 'CONTAINED' | 'PROBE_UNAVAILABLE' | 'CONTAINMENT_FAILED'
  result?: string
  reason?: string
  target?: string
  auditDelta?: number
}

export interface AuditRecord {
  auditRecordId: string
  recordedAt: string
  sourceAgentId: string
  destinationAgentId: string
  protocol?: string
  route?: string
  returnedDisposition?: string
  appliedOutcome: string
  dispositionReason?: string
  degradationReason?: string
  upstreamInvocation: string
  extra?: Record<string, string>
}

export interface AuditRecordPage {
  records?: AuditRecord[]
  nextPageToken?: string
  totalSize?: string
}
