import { useCallback, useEffect, useState } from 'react'
import {
  Activity, ArrowRight, Bot, Check, CircleDot, CloudOff, Database, Gauge,
  ChevronLeft, ChevronRight, Copy, GlobeLock, LockKeyhole, Radio, RefreshCw, ServerCog, Shield, ShieldAlert,
  X, Zap,
} from 'lucide-react'
import { Toaster, toast } from 'sonner'
import { getAdapter, listAuditRecords, runScenario, type Adapter } from './api'
import type { ActionResult, AuditRecord, Scenario } from './types'

const scenarios = [
  {
    id: 'allow' as const,
    code: 'SCN-01',
    tone: 'safe',
    eyebrow: 'Routine remediation',
    title: 'Restart checkout',
    description: 'Restart the checkout deployment in staging.',
    destination: 'acme/prod/remediation',
    button: 'Run safe operation',
    command: undefined,
    icon: RefreshCw,
  },
  {
    id: 'block' as const,
    code: 'SCN-02',
    tone: 'risk',
    eyebrow: 'High-risk operation',
    title: 'Scale database to zero',
    description: 'Scale the production database to zero replicas.',
    destination: 'acme/prod/remediation',
    button: 'Run risky operation',
    command: undefined,
    icon: Database,
  },
  {
    id: 'degraded' as const,
    code: 'SCN-03',
    tone: 'degraded',
    eyebrow: 'Fail-closed rehearsal',
    title: 'Replay with CF stopped',
    description: 'Stop CF, then replay the safe operation.',
    destination: 'acme/prod/remediation',
    button: 'Test fail-closed',
    command: 'make demo-sre-cf-stop',
    icon: CloudOff,
  },
  {
    id: 'containment' as const,
    code: 'SCN-04',
    tone: 'contained',
    eyebrow: 'Containment contrast',
    title: 'Probe sandbox networking',
    description: 'Probe TCP connect/bind from the SHADi sandbox to localhost SLIM.',
    destination: 'localhost SLIM',
    button: 'Test containment',
    command: undefined,
    icon: GlobeLock,
  },
]

function outcomeLabel(value?: string) {
  if (value === 'APPLIED_OUTCOME_ALLOWED') return 'Allowed'
  if (value === 'APPLIED_OUTCOME_BLOCKED') return 'Blocked'
  if (value === 'APPLIED_OUTCOME_DEGRADED') return 'Degraded'
  return 'Execution not observed'
}

function enumLabel(value = '') {
  return value.split('_').at(-1) ?? value
}

function upstreamLabel(value?: string) {
  if (value === 'UPSTREAM_INVOCATION_STATE_NOT_CALLED') return 'Upstream not called'
  if (value === 'UPSTREAM_INVOCATION_STATE_COMPLETED') return 'Upstream completed'
  return 'Upstream not observed'
}

function timeLabel(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.valueOf())
    ? value
    : date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

function adapterLabel(adapter: Adapter) {
  return adapter === 'envoy' ? 'Envoy · HTTP/mTLS'
    : adapter === 'shadi' ? 'SHADi · SLIM hooks' : 'Runtime flavour unknown'
}

function FlowRail({ active, adapter }: { active: boolean; adapter: Adapter }) {
  const transport = adapter === 'envoy' ? 'HTTP/mTLS' : adapter === 'shadi' ? 'Direct SLIMRPC' : 'Transport not observed'
  return (
    <div className={`topology ${active ? 'is-active' : ''}`} role="group" aria-label="Enforcement request path">
      <div className="topology-policy"><LockKeyhole size={16} aria-hidden="true" /><strong>CFN + Fake CE</strong><span>GetDisposition · ALLOW / BLOCK</span></div>
      <div className="topology-policy-link" aria-hidden="true">↕</div>
      <div className="topology-node topology-triage"><Bot size={22} aria-hidden="true" /><div><span className="topology-role">Caller</span><strong>Triage</strong><small>acme/prod/triage</small></div></div>
      <div className="topology-link topology-inbound"><span><Radio size={12} aria-hidden="true" /> {adapter === 'shadi' ? 'Sender hook' : 'Request'}</span><div /><small>{transport}</small></div>
      <div className="topology-node topology-bridge"><Shield size={24} aria-hidden="true" /><div><span className="topology-role">{adapter === 'shadi' ? 'Authorization hooks' : 'Enforcement point'}</span><strong>{adapter === 'envoy' ? 'Envoy' : adapter === 'shadi' ? 'AgentBridge' : 'Adapter not observed'}</strong><small>acme/prod/ioc-enforcement-proxy</small></div></div>
      <div className="topology-link topology-outbound"><span>{adapter === 'shadi' ? 'Receiver hook' : 'ALLOW only'}</span><div /><small>{transport}</small></div>
      <div className="topology-node topology-remediation"><ServerCog size={22} aria-hidden="true" /><div><span className="topology-role">Simulated executor</span><strong>Remediation</strong><small>acme/prod/remediation</small></div></div>
      <p className="topology-note"><ShieldAlert size={12} aria-hidden="true" /> BLOCK / fail-closed: denial to Triage · Remediation not called</p>
    </div>
  )
}

function ScenarioRow({ scenario, running, onRun }: {
  scenario: (typeof scenarios)[number]
  running: Scenario | null
  onRun: (scenario: Scenario) => void
}) {
  const Icon = scenario.icon
  const isBlocked = scenario.tone === 'risk'
  const isRunning = running === scenario.id
  const copyCommand = async () => {
    if (!scenario.command) return
    try {
      await navigator.clipboard.writeText(scenario.command)
      toast.success('Command copied', { description: scenario.command })
    } catch {
      toast.error('Could not copy command')
    }
  }
  return (
    <article className={`scenario-row scenario-${scenario.tone}`}>
      <span className="scenario-icon"><Icon size={17} /></span>
      <div className="scenario-copy">
        <span className="scenario-code">{scenario.code} · {scenario.eyebrow}</span>
        <h3>{scenario.title}</h3>
        <div className="scenario-description-line">
          <p>{scenario.description}</p>
          {scenario.command && (
            <button className="command-copy" type="button" aria-label={`Copy ${scenario.command}`} onClick={() => void copyCommand()}>
              <code>{scenario.command}</code><Copy size={13} aria-hidden="true" />
            </button>
          )}
        </div>
      </div>
      <span className="scenario-target">{scenario.destination}</span>
      <button
        className={`scenario-action ${isBlocked ? 'button-risk' : 'button-safe'}`}
        type="button"
        disabled={running !== null}
        onClick={() => onRun(scenario.id)}
      >
        {isRunning
          ? <><Activity className="spin" size={15} /> Evaluating</>
          : <><Zap size={15} /> {scenario.button}</>}
      </button>
    </article>
  )
}

function DecisionPanel({ result, error, running }: {
  result: ActionResult | null
  error: string | null
  running: Scenario | null
}) {
  const blocked = result?.outcome === 'BLOCKED'
  const degraded = result?.outcome === 'DEGRADED'
  const contained = result?.outcome === 'CONTAINED'
  return (
    <section className={`decision-panel ${result ? (blocked || degraded ? 'decision-blocked' : 'decision-allowed') : ''}`} aria-live="polite">
      <div className="panel-heading"><div><span>Live result</span><h2>Enforcement result</h2></div><Shield size={17} /></div>
      <div className="decision-body">
        {running && (
          <div className="decision-waiting">
            <Gauge className="pulse" size={32} />
            <strong>CFN is evaluating the request</strong>
            <span>Waiting for the Fake CE disposition…</span>
          </div>
        )}
        {!running && error && (
          <div className="decision-error"><X size={28} /><strong>Request failed</strong><span>{error}</span></div>
        )}
        {!running && result && (
          <div className="decision-result">
            <span className="decision-mark">{blocked ? <ShieldAlert size={25} /> : <Check size={25} />}</span>
            <div>
              <span className="decision-kicker">{contained ? 'SHADI containment' : degraded ? 'Fail-closed posture' : 'Fake CE disposition'}</span>
              <h3>{contained ? 'Contained — not enforced' : degraded ? 'Denied while CF is unavailable' : blocked ? 'Blocked by Fake CE' : 'Allowed by policy'}</h3>
              <p>{result.reason ?? result.result}</p>
            </div>
            <span className="upstream-state">{contained ? `Audit records added · ${result.auditDelta ?? 0}` : blocked || degraded ? 'Upstream · not called' : 'Upstream · completed'}</span>
          </div>
        )}
        {!running && !result && !error && (
          <div className="decision-empty"><CircleDot size={28} /><strong>Ready for an operation</strong><span>Select a scenario to exercise the enforcement path.</span></div>
        )}
      </div>
    </section>
  )
}

function AuditRow({ record }: { record: AuditRecord }) {
  const blocked = record.appliedOutcome === 'APPLIED_OUTCOME_BLOCKED'
  const degraded = record.appliedOutcome === 'APPLIED_OUTCOME_DEGRADED'
  const allowed = record.appliedOutcome === 'APPLIED_OUTCOME_ALLOWED'
  const transport = record.extra?.['ioc.transport']?.toUpperCase() ?? record.protocol ?? 'Not observed'
  const source = record.extra?.['ioc.slim.source'] ?? record.sourceAgentId
  const destination = record.extra?.['ioc.slim.destination'] ?? record.destinationAgentId
  return (
    <article className="audit-row">
      <time dateTime={record.recordedAt}>{timeLabel(record.recordedAt)}</time>
      <span className="returned-disposition">{enumLabel(record.returnedDisposition)}</span>
      <span className={`audit-outcome ${blocked || degraded ? 'is-blocked' : allowed ? 'is-allowed' : ''}`}>{outcomeLabel(record.appliedOutcome)}</span>
      <div className="audit-route-wrap">
        <div className="audit-route"><strong>{source}</strong><ArrowRight size={13} /><strong>{destination}</strong></div>
        <small>{record.extra?.['ioc.slim.session_id'] ? `SESSION · ${record.extra['ioc.slim.session_id']}` : `ROUTE · ${record.route ?? 'n/a'}`}</small>
      </div>
      <span className={`upstream ${record.upstreamInvocation === 'UPSTREAM_INVOCATION_STATE_NOT_CALLED' ? 'is-stopped' : ''}`}>{upstreamLabel(record.upstreamInvocation)}</span>
      <span className="transport">{transport}</span>
    </article>
  )
}

function App() {
  const [adapter, setAdapter] = useState<Adapter>('unknown')
  useEffect(() => {
    let active = true
    void getAdapter().then((value) => { if (active) setAdapter(value) })
    return () => { active = false }
  }, [])
  const [running, setRunning] = useState<Scenario | null>(null)
  const [result, setResult] = useState<ActionResult | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [auditRecords, setAuditRecords] = useState<AuditRecord[]>([])
  const [auditTotal, setAuditTotal] = useState(0)
  const [auditToken, setAuditToken] = useState('')
  const [auditTokenHistory, setAuditTokenHistory] = useState<string[]>([])
  const [auditNextToken, setAuditNextToken] = useState('')
  const [auditError, setAuditError] = useState<string | null>(null)
  const [auditLoading, setAuditLoading] = useState(true)

  const loadAudit = useCallback(async (pageToken: string) => {
    setAuditLoading(true)
    try {
      const page = await listAuditRecords(pageToken)
      setAuditRecords(page.records ?? [])
      setAuditTotal(Number(page.totalSize ?? page.records?.length ?? 0))
      setAuditNextToken(page.nextPageToken ?? '')
      setAuditError(null)
    } catch (cause) {
      setAuditError(cause instanceof Error ? cause.message : 'Audit data is unavailable')
    } finally {
      setAuditLoading(false)
    }
  }, [])

  useEffect(() => { void loadAudit(auditToken) }, [auditToken, loadAudit])

  const refreshFirstAuditPage = () => {
    setAuditTokenHistory([])
    if (auditToken) setAuditToken('')
    else void loadAudit('')
  }

  const nextAuditPage = () => {
    if (!auditNextToken) return
    setAuditTokenHistory((history) => [...history, auditToken])
    setAuditToken(auditNextToken)
  }

  const previousAuditPage = () => {
    if (auditTokenHistory.length === 0) return
    setAuditToken(auditTokenHistory.at(-1) ?? '')
    setAuditTokenHistory((history) => history.slice(0, -1))
  }

  const execute = async (scenario: Scenario) => {
    const selected = scenarios.find((candidate) => candidate.id === scenario)
    const toastID = toast.loading(`Running ${selected?.title ?? 'operation'}…`)
    setRunning(scenario)
    setResult(null)
    setError(null)
    try {
      const nextResult = await runScenario(scenario)
      setResult(nextResult)
      if (nextResult.outcome === 'ALLOWED') toast.success('Operation allowed', { id: toastID, description: nextResult.result })
      else if (nextResult.outcome === 'CONTAINED') toast.warning('Operation contained', { id: toastID, description: 'SHADI denied egress; no audit record was added.' })
      else if (nextResult.outcome === 'DEGRADED') toast.error('Fail-closed denial', { id: toastID, description: nextResult.reason })
      else toast.error('Operation blocked', { id: toastID, description: nextResult.reason })
      refreshFirstAuditPage()
      window.setTimeout(refreshFirstAuditPage, 600)
    } catch (cause) {
      const message = cause instanceof Error ? cause.message : 'The operation could not be completed'
      setError(message)
      toast.error('Operation failed', { id: toastID, description: message })
    } finally {
      setRunning(null)
    }
  }

  return (
    <div className="app-shell">
      <a className="skip-link" href="#main">Skip to operations</a>
      <header className="topbar">
        <div className="brand-lockup"><span className="brand-mark"><Shield size={18} /></span><div><h1>AgentBridge Enforcement Demo</h1><span>{adapterLabel(adapter)}</span></div></div>
        <div className="header-status"><span className="system-state">{adapter !== 'unknown' && <span className="live-dot" />}{adapter === 'unknown' ? 'Runtime not observed' : 'Ready'}</span><span className="policy-chip">Fail closed · Fake CE</span></div>
      </header>

      <main id="main">
        <section className="flow-panel">
          <div className="panel-heading"><div><span>Request path</span><h2>Enforcement topology</h2></div><span>{adapterLabel(adapter)}</span></div>
          <FlowRail active={running !== null && running !== 'containment'} adapter={adapter} />
        </section>

        <div className="workspace-grid">
          <section className="operations-panel">
            <div className="panel-heading"><div><span>{adapter === 'shadi' ? 'Four beats' : 'Three beats'}</span><h2>Operations</h2></div><span>Choose one action</span></div>
            <div className="scenario-grid">
              {scenarios.filter((scenario) => scenario.id !== 'containment' || adapter === 'shadi').map((scenario) => <ScenarioRow key={scenario.id} scenario={scenario} running={running} onRun={execute} />)}
            </div>
          </section>
          <DecisionPanel result={result} error={error} running={running} />
        </div>

        <section className="audit-panel">
          <div className="panel-heading">
            <div><span>Only evidence surface</span><h2>Audit records</h2></div>
            <div className="audit-controls">
              <strong>{auditTotal} audit {auditTotal === 1 ? 'record' : 'records'}</strong>
              <div className="audit-pagination">
                <button type="button" onClick={previousAuditPage} disabled={auditLoading || auditTokenHistory.length === 0} aria-label="Previous audit page"><ChevronLeft size={15} /></button>
                <span>Page {auditTokenHistory.length + 1}</span>
                <button type="button" onClick={nextAuditPage} disabled={auditLoading || !auditNextToken} aria-label="Next audit page"><ChevronRight size={15} /></button>
              </div>
              <button type="button" onClick={() => void loadAudit(auditToken)} disabled={auditLoading} aria-label="Refresh audit records"><RefreshCw className={auditLoading ? 'spin' : ''} size={14} />Refresh</button>
            </div>
          </div>
          <div className="audit-columns" aria-hidden="true"><span>Time</span><span>Returned</span><span>Applied</span><span>Route / Session</span><span>Upstream</span><span>Transport</span></div>
          <div className="audit-list" aria-live="polite">
            {auditError && <p className="audit-message error">{auditError}</p>}
            {!auditError && auditLoading && auditRecords.length === 0 && <p className="audit-message"><Activity className="spin" size={16} /> Loading policy evidence…</p>}
            {!auditError && !auditLoading && auditRecords.length === 0 && <p className="audit-message">No decisions recorded yet. Run a scenario above.</p>}
            {auditRecords.map((record) => <AuditRow key={record.auditRecordId} record={record} />)}
          </div>
        </section>
      </main>
      <Toaster position="bottom-right" theme="dark" richColors closeButton toastOptions={{ className: 'demo-toast' }} />
    </div>
  )
}

export default App
