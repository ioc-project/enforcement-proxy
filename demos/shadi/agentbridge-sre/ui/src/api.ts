import type { ActionResult, AuditRecordPage, Scenario } from './types'

export type Adapter = 'envoy' | 'shadi' | 'unknown'

export async function getAdapter(): Promise<Adapter> {
  try {
    const response = await fetch('/healthz')
    if (!response.ok) return 'unknown'
    const health = await response.json()
    return health?.ready === true && (health.adapter === 'envoy' || health.adapter === 'shadi')
      ? health.adapter : 'unknown'
  } catch {
    return 'unknown'
  }
}

async function readJSON<T>(response: Response): Promise<T> {
  const body = (await response.json()) as T
  if (!response.ok && !(body as ActionResult).outcome) {
    throw new Error(`Request failed with HTTP ${response.status}`)
  }
  return body
}

export async function runScenario(scenario: Scenario): Promise<ActionResult> {
  if (scenario === 'containment') return runContainment()
  const response = await fetch(`/api/actions/${scenario}`, { method: 'POST' })
  return readJSON<ActionResult>(response)
}

async function readAuditPage(pageSize: number, pageToken = ''): Promise<AuditRecordPage> {
  const query = new URLSearchParams({ pageSize: String(pageSize) })
  if (pageToken) query.set('pageToken', pageToken)
  const response = await fetch(`/audit/v1/audit-records?${query}`, {
    headers: { Accept: 'application/json' },
  })
  if (!response.ok) {
    throw new Error(`Audit request failed with HTTP ${response.status}`)
  }
  return (await response.json()) as AuditRecordPage
}

export async function listAuditRecords(pageToken = ''): Promise<AuditRecordPage> {
  return readAuditPage(3, pageToken)
}

export async function runContainment(): Promise<ActionResult> {
  const before = Number((await readAuditPage(1)).totalSize ?? 0)
  const response = await fetch('/containment/demo/egress')
  const result = await readJSON<{ contained: boolean; target: string; reason: string }>(response)
  const after = Number((await readAuditPage(1)).totalSize ?? 0)
  return {
    outcome: result.contained ? 'CONTAINED' : 'DEGRADED',
    target: result.target,
    reason: result.reason,
    auditDelta: after - before,
  }
}
