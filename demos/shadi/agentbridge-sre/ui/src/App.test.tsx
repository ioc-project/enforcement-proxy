import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import App from './App'

const allowedRecord = {
  auditRecordId: 'audit-allow',
  recordedAt: '2026-09-16T08:46:17Z',
  sourceAgentId: 'acme/prod/triage',
  destinationAgentId: 'remediation-agent',
  appliedOutcome: 'APPLIED_OUTCOME_ALLOWED',
  returnedDisposition: 'DISPOSITION_ACTION_ALLOW',
  upstreamInvocation: 'UPSTREAM_INVOCATION_STATE_COMPLETED',
  extra: {
    'ioc.transport': 'slim',
    'ioc.slim.source': 'acme/prod/triage',
    'ioc.slim.destination': 'acme/prod/remediation',
    'ioc.slim.session_id': 'session-42',
  },
}

const blockedRecord = {
  ...allowedRecord,
  auditRecordId: 'audit-block',
  recordedAt: '2026-09-16T08:47:17Z',
  appliedOutcome: 'APPLIED_OUTCOME_BLOCKED',
  returnedDisposition: 'DISPOSITION_ACTION_BLOCK',
  upstreamInvocation: 'UPSTREAM_INVOCATION_STATE_NOT_CALLED',
  extra: { ...allowedRecord.extra, 'ioc.slim.session_id': 'session-99' },
}

describe('SRE enforcement console', () => {
  let fetchMock: ReturnType<typeof vi.fn>

  beforeEach(() => {
    fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/healthz') return new Response(JSON.stringify({ ready: true, adapter: 'shadi' }))
      if (url.startsWith('/audit/')) {
        const secondPage = url.includes('pageToken=cursor-2')
        return new Response(JSON.stringify({
          records: [secondPage ? blockedRecord : allowedRecord],
          totalSize: '2',
          nextPageToken: secondPage ? '' : 'cursor-2',
        }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      if (url.endsWith('/allow')) {
        return new Response(
          JSON.stringify({
            outcome: 'ALLOWED',
            result: 'Remediation executed (simulated): restart the checkout deployment in staging',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response(JSON.stringify({ outcome: 'BLOCKED', reason: 'blocked by enforcement' }), {
        status: 403,
        headers: { 'Content-Type': 'application/json' },
      })
    })
    vi.stubGlobal('fetch', fetchMock)
  })

  afterEach(() => {
    toast.dismiss()
    cleanup()
    vi.unstubAllGlobals()
  })

  it('shows Envoy HTTP/mTLS without SLIM sessions or a containment probe', async () => {
    const originalFetch = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => {
      if (String(input) === '/healthz') return new Response(JSON.stringify({ ready: true, adapter: 'envoy' }))
      if (String(input).startsWith('/audit/')) return new Response(JSON.stringify({ records: [{
        ...allowedRecord, extra: {}, destinationAgentId: 'acme/prod/remediation',
      }], totalSize: '1' }))
      return originalFetch(input)
    })
    render(<App />)

    const topology = screen.getByRole('group', { name: 'Enforcement request path' })
    expect(await within(topology).findByText('Envoy')).toBeInTheDocument()
    expect(screen.getAllByText('Envoy · HTTP/mTLS').length).toBeGreaterThan(0)
    expect(within(topology).queryByText(/SLIM|Session A|Session B/)).not.toBeInTheDocument()
    await screen.findByText('1 audit record')
    expect(screen.queryAllByText(/SLIM|SESSION/)).toHaveLength(0)
    expect(screen.getByText('Not observed')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Test containment' })).not.toBeInTheDocument()
    for (const name of ['Run safe operation', 'Run risky operation', 'Test fail-closed']) {
      expect(screen.getByRole('button', { name })).toBeEnabled()
    }
    await userEvent.click(screen.getByRole('button', { name: 'Run safe operation' }))
    expect(await screen.findByText('Allowed by policy')).toBeInTheDocument()
  })

  it('keeps the flavour neutral and containment hidden until health is observed', async () => {
    const originalFetch = fetchMock.getMockImplementation()!
    let resolveHealth!: (response: Response) => void
    fetchMock.mockImplementation((input: RequestInfo | URL) => String(input) === '/healthz'
      ? new Promise<Response>((resolve) => { resolveHealth = resolve })
      : originalFetch(input))
    render(<App />)

    expect(screen.getAllByText('Runtime flavour unknown').length).toBeGreaterThan(0)
    expect(screen.queryByText('Online')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Test containment' })).not.toBeInTheDocument()
    expect(screen.getByRole('group', { name: 'Enforcement request path' })).not.toHaveTextContent(/SLIM|Session A|Session B/)
    resolveHealth(new Response(JSON.stringify({ ready: true, adapter: 'shadi' })))
    expect(await screen.findByRole('button', { name: 'Test containment' })).toBeEnabled()
    expect(screen.getByRole('group', { name: 'Enforcement request path' })).toHaveTextContent('Sender hook')
    expect(screen.getByRole('group', { name: 'Enforcement request path' })).toHaveTextContent('Receiver hook')
    expect(screen.getByText('localhost SLIM')).toBeInTheDocument()
  })

  it('keeps an unavailable health response neutral', async () => {
    const originalFetch = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => String(input) === '/healthz'
      ? new Response('Unavailable', { status: 503 })
      : originalFetch(input))
    render(<App />)
    await screen.findByText('2 audit records')
    expect(screen.getAllByText('Runtime flavour unknown').length).toBeGreaterThan(0)
    expect(screen.queryByRole('button', { name: 'Test containment' })).not.toBeInTheDocument()
  })

  it('runs the safe operation and presents the allowed decision', async () => {
    render(<App />)

    await userEvent.click(screen.getByRole('button', { name: /run safe operation/i }))

    expect(await screen.findByText('Allowed by policy')).toBeInTheDocument()
    expect(screen.getAllByText(/remediation executed/i).length).toBeGreaterThan(0)
    expect(fetchMock).toHaveBeenCalledWith('/api/actions/allow', { method: 'POST' })
  })

  it('does not label hosted authorization as completed execution', async () => {
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => new Response(JSON.stringify(String(input) === '/healthz'
      ? { ready: true, adapter: 'shadi' } : { records: [{
      ...blockedRecord,
      appliedOutcome: 'APPLIED_OUTCOME_UNSPECIFIED',
      upstreamInvocation: 'UPSTREAM_INVOCATION_STATE_UNSPECIFIED',
      authorization: { point: 'sender' },
    }], totalSize: '1' }), { headers: { 'Content-Type': 'application/json' } }))
    render(<App />)
    expect(await screen.findByText('Execution not observed')).toBeInTheDocument()
    expect(screen.getByText('Upstream not observed')).toBeInTheDocument()
    expect(screen.queryByText('Upstream completed')).not.toBeInTheDocument()
    expect(screen.getByText('BLOCK')).toBeInTheDocument()
    expect(screen.getByText('Execution not observed')).not.toHaveClass('is-allowed')
    expect(screen.getByText('Execution not observed')).not.toHaveClass('is-blocked')
  })

  it.each([
    ['missing', undefined, undefined],
    ['empty', '', ''],
    ['unrecognized', 'FUTURE_ALLOWED', 'FUTURE_COMPLETED'],
  ])('keeps %s execution evidence neutral despite a returned ALLOW', async (_name, appliedOutcome, upstreamInvocation) => {
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => new Response(JSON.stringify(String(input) === '/healthz'
      ? { ready: true, adapter: 'shadi' } : { records: [{
      ...allowedRecord,
      appliedOutcome,
      upstreamInvocation,
    }], totalSize: '1' }), { headers: { 'Content-Type': 'application/json' } }))
    render(<App />)

    expect(await screen.findByText('Execution not observed')).toBeInTheDocument()
    expect(screen.getByText('Upstream not observed')).toBeInTheDocument()
    expect(screen.getByText('ALLOW')).toBeInTheDocument()
    expect(screen.queryByText('Allowed')).not.toBeInTheDocument()
    expect(screen.queryByText('Upstream completed')).not.toBeInTheDocument()
    expect(screen.getByText('Execution not observed')).not.toHaveClass('is-allowed')
    expect(screen.getByText('Execution not observed')).not.toHaveClass('is-blocked')
    expect(screen.getByText('Upstream not observed')).not.toHaveClass('is-stopped')
  })

  it.each([
    ['APPLIED_OUTCOME_ALLOWED', 'Allowed', 'is-allowed', 'UPSTREAM_INVOCATION_STATE_COMPLETED', 'Upstream completed'],
    ['APPLIED_OUTCOME_BLOCKED', 'Blocked', 'is-blocked', 'UPSTREAM_INVOCATION_STATE_NOT_CALLED', 'Upstream not called'],
    ['APPLIED_OUTCOME_DEGRADED', 'Degraded', 'is-blocked', 'UPSTREAM_INVOCATION_STATE_NOT_CALLED', 'Upstream not called'],
  ])('preserves observed %s evidence separately from the returned disposition', async (appliedOutcome, label, tone, upstreamInvocation, upstream) => {
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => new Response(JSON.stringify(String(input) === '/healthz'
      ? { ready: true, adapter: 'shadi' } : { records: [{
      ...allowedRecord,
      appliedOutcome,
      upstreamInvocation,
    }], totalSize: '1' }), { headers: { 'Content-Type': 'application/json' } }))
    render(<App />)

    expect(await screen.findByText(label)).toHaveClass(tone)
    expect(screen.getByText(upstream)).toBeInTheDocument()
    expect(screen.getByText('ALLOW')).toBeInTheDocument()
  })

  it('shows real audit evidence with the upstream state', async () => {
    render(<App />)

    expect((await screen.findAllByText('acme/prod/remediation')).length).toBeGreaterThan(0)
    expect(screen.queryByText('remediation-agent')).not.toBeInTheDocument()
    expect(screen.getByText('Upstream completed')).toBeInTheDocument()
    expect(screen.getByText('SLIM')).toBeInTheDocument()
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
  })

  it('names every participant in the reference MAS topology', async () => {
    render(<App />)

    expect(screen.getByText('Triage')).toBeInTheDocument()
    expect(await screen.findByText('AgentBridge')).toBeInTheDocument()
    expect(screen.getByText('Remediation')).toBeInTheDocument()
    expect(screen.getAllByText('acme/prod/triage').length).toBeGreaterThan(0)
    expect(screen.getAllByText('acme/prod/ioc-enforcement-proxy').length).toBeGreaterThan(0)
    expect(screen.getAllByText('acme/prod/remediation').length).toBeGreaterThan(0)
  })

  it('shows all audit evidence required by the scenario', async () => {
    render(<App />)

    expect(await screen.findByText('ALLOW')).toBeInTheDocument()
    expect(screen.getByText('Allowed')).toBeInTheDocument()
    expect(screen.getByText(/session-42/)).toBeInTheDocument()
  })

  it('presents the complete demo as a compact evidence console', async () => {
    render(<App />)

    expect(screen.getByRole('heading', { name: 'AgentBridge Enforcement Demo' })).toBeInTheDocument()
    expect(screen.queryByText(/Every agent action/i)).not.toBeInTheDocument()
    expect(await screen.findByText('2 audit records')).toBeInTheDocument()
    for (const heading of ['Returned', 'Applied', 'Route / Session', 'Upstream', 'Transport']) {
      expect(screen.getByText(heading)).toBeInTheDocument()
    }
  })

  it('navigates through cursor-paginated audit evidence', async () => {
    render(<App />)

    expect(await screen.findByText(/session-42/)).toBeInTheDocument()
    expect(screen.getByText('Page 1')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Next audit page' }))
    expect(await screen.findByText(/session-99/)).toBeInTheDocument()
    expect(screen.getByText('Page 2')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Previous audit page' }))
    expect(await screen.findByText(/session-42/)).toBeInTheDocument()
  })

  it('shows operation feedback in a toast', async () => {
    render(<App />)

    await userEvent.click(screen.getByRole('button', { name: /run safe operation/i }))

    expect((await screen.findAllByText('Operation allowed')).length).toBeGreaterThan(0)
  })

  it('copies the CF stop command from the fail-closed scenario', async () => {
    const user = userEvent.setup()
    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    render(<App />)

    await user.click(screen.getByRole('button', { name: 'Copy make demo-sre-cf-stop' }))

    expect(writeText).toHaveBeenCalledWith('make demo-sre-cf-stop')
    expect(await screen.findByText('Command copied')).toBeInTheDocument()
  })

})
