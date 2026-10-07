import { afterEach, describe, expect, it, vi } from 'vitest'
import { getAdapter, listAuditRecords, runContainment, runScenario } from './api'

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('getAdapter', () => {
  it.each(['envoy', 'shadi'] as const)('reads the ready %s runtime from health', async (adapter) => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ ready: true, adapter })))
    vi.stubGlobal('fetch', fetchMock)
    await expect(getAdapter()).resolves.toBe(adapter)
    expect(fetchMock).toHaveBeenCalledWith('/healthz')
  })
  it.each([{ ready: true, adapter: 'future' }, { ready: false, adapter: 'shadi' }, {}])('keeps invalid health neutral: %j', async (health) => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(health))))
    await expect(getAdapter()).resolves.toBe('unknown')
  })
  it('keeps a failed health request neutral', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('Unavailable')))
    await expect(getAdapter()).resolves.toBe('unknown')
  })
})

describe('runScenario', () => {
  it('returns a Fake CE block response even when the API uses HTTP 403', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ outcome: 'BLOCKED', reason: 'blocked by enforcement' }), {
        status: 403,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    await expect(runScenario('block')).resolves.toEqual({
      outcome: 'BLOCKED',
      reason: 'blocked by enforcement',
    })
    expect(fetchMock).toHaveBeenCalledWith('/api/actions/block', { method: 'POST' })
  })
})

describe('listAuditRecords', () => {
  it('requests the latest policy evidence from the audit gateway', async () => {
    const record = {
      auditRecordId: 'audit-1',
      recordedAt: '2026-09-16T08:46:17Z',
      sourceAgentId: 'acme/prod/triage',
      destinationAgentId: 'remediation-agent',
      appliedOutcome: 'APPLIED_OUTCOME_BLOCKED',
      upstreamInvocation: 'UPSTREAM_INVOCATION_STATE_NOT_CALLED',
      extra: { 'ioc.transport': 'slim' },
    }
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ records: [record], totalSize: '1' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    await expect(listAuditRecords()).resolves.toEqual({ records: [record], totalSize: '1' })
    expect(fetchMock).toHaveBeenCalledWith('/audit/v1/audit-records?pageSize=3', {
      headers: { Accept: 'application/json' },
    })
  })

  it('passes the opaque cursor when requesting another audit page', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ records: [], totalSize: '4', nextPageToken: '' }), { status: 200 }),
    )
    vi.stubGlobal('fetch', fetchMock)

    await listAuditRecords('cursor-2')

    expect(fetchMock).toHaveBeenCalledWith('/audit/v1/audit-records?pageSize=3&pageToken=cursor-2', {
      headers: { Accept: 'application/json' },
    })
  })
})

describe('runContainment', () => {
  it('proves that denied egress creates no audit record', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ records: [], totalSize: '3' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ contained: true, target: 'example.com:443', reason: 'permission denied' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ records: [], totalSize: '3' }), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(runContainment()).resolves.toMatchObject({
      outcome: 'CONTAINED',
      target: 'example.com:443',
      auditDelta: 0,
    })
  })
})
