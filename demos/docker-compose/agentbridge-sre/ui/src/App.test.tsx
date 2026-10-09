import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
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
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('cancels the delayed audit refresh when the console unmounts', async () => {
    const view = render(<App />)
    await screen.findByText('2 audit records')
    await userEvent.click(screen.getByRole('button', { name: /run safe operation/i }))
    const calls = fetchMock.mock.calls.length
    view.unmount()
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 650)) })
    expect(fetchMock.mock.calls.length).toBe(calls)
  })

  it('runs the safe operation and presents the allowed decision', async () => {
    render(<App />)

    await userEvent.click(screen.getByRole('button', { name: /run safe operation/i }))

    expect(await screen.findByText('Allowed by policy')).toBeInTheDocument()
    expect(screen.getAllByText(/remediation executed/i).length).toBeGreaterThan(0)
    expect(fetchMock).toHaveBeenCalledWith('/api/actions/allow', { method: 'POST' })
  })

  it('presents unavailable containment without claiming CF denied an action', async () => {
    const previous = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => {
      if (String(input) === '/containment/demo/egress') {
        return new Response(JSON.stringify({ contained: false, adapter: 'envoy', reason: 'SHADi probe unavailable in Envoy' }))
      }
      return previous(input)
    })
    render(<App />)
    await userEvent.click(screen.getByRole('button', { name: /containment/i }))
    expect(await screen.findByText('Probe unavailable in this flavour')).toBeInTheDocument()
    expect(screen.queryByText('Denied while CF is unavailable')).not.toBeInTheDocument()
    expect(screen.queryByText('Allowed by policy')).not.toBeInTheDocument()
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
    expect(screen.getByText('AgentBridge')).toBeInTheDocument()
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

    await user.click(screen.getByRole('button', { name: 'Copy make demo name=sre action=cf-stop' }))

    expect(writeText).toHaveBeenCalledWith('make demo name=sre action=cf-stop')
    expect(await screen.findByText('Command copied')).toBeInTheDocument()
  })

})
