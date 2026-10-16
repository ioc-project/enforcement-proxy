# Demo scenario - 20 October 2026: an SRE MAS under sender authorization

**Historical scenario:** Rafael retired the SRE demo implementation on 2026-10-13;
the executable demo set now contains only NOA (the Financial Assistant demo was removed on 2026-10-14). The scenario and
dated qualification below remain a historical record, not a current runnable profile.

**Category: source.** ADRs [0032](../decisions/0032-the-reference-demo-is-a-purpose-built-slim-mas.md)
and [0034](../decisions/0034-demo-profiles-and-permitted-claims.md) own the scenario
and permitted claims. [ADR 0041](../decisions/0041-shadi-sender-verifier-replaces-slim-relay.md)
changes only AgentBridge's implementation from a middle relay to a sender verifier.

**Implementation evidence, 2026-10-08:** the migrated SRE harness passed real
CF/OXP allow, block and CF-outage runs. See [NOA demo evidence](../../demos/docker-compose/noa/README.md#what-verify-proves)
and the [historical runbook](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/blob/6716e73/demos/docker-compose/agentbridge-sre/README.md).
This is a deterministic demo CE, not production semantic policy qualification.

## Delivery ownership

[ADR 0040](../decisions/0040-mas-lab-is-the-validation-venue.md) accepts MAS-Lab
as the validation venue. The runs below are local qualification, not a MAS-Lab
run or measured internal-NOA KPI evidence. The scenario's venue acceptance and
latency/coverage KPIs still require a recorded run there.

Corentin owns AgentBridge integration and qualification; Jean owns overall scope
and architecture/security review; Rafael owns CF/API and audit interfaces.
Beads owns current assignments and release state, not this runbook.

## What is demonstrated

A trusted SHADi sender host asks the shared Go enforcement API for authorization
before invoking A2A transport. CF calls a deterministic external CE. Explicit
allow sends once to the intended peer; block or failure prevents sending.
The SHADi wrapper publishes nothing: it passes the activity's trace/span pair and the Observe
session id (`ioc.observe.session_id`) to the verifier, and the CE reads the session context from OXP.
The reusable verifier does not publish content.

This is the integration profile. The CE binds the tool input to the call by tool name and the session id is
sender-asserted, so it does not establish payload-aware CASA/OXP policy evaluation.
MCP, LLM HTTPS and arbitrary-MAS deployment compatibility are not claims.

## The MAS

The SRE application retains its incident/remediation behavior, HTTP UI and
independent remediation execution counter. Trusted sender/receiver hosts use
direct A2A over SLIM. The receiving host verifies identity and delegates to the
existing SRE application; there is no external receiver authorization gate.

```mermaid
flowchart LR
    T[Triage application] --> S[Trusted sender host]
    S -->|mTLS evaluate: activity references| G[Shared Go authorization API]
    G --> CF[CF and deterministic CE]
    S -->|A2A over SLIM, only after allow| R[Trusted receiver host]
    R --> A[Remediation application]
    G -.->|authorization record| J[ioc-mediation-core and PostgreSQL]
    S -.->|linked reply observation| G
```

No middle enforcement SLIM node or two-session relay remains. Operators configure
the trusted hosts, their identities and permitted peers. This requires explicit
application steering and does not establish adoption without configuration.

## The four beats

| # | Action | Expected evidence |
|---|---|---|
| 1 | Triage asks for the allow scenario | CF allow, one remediation execution, one authorization and one linked reply |
| 2 | Triage asks for the block scenario | CF block, explicit sender rejection, zero remediation executions |
| 3 | Stop CF, replay allow | Fail-closed sender rejection, classified authorization failure, zero executions |
| 4 | Separate SHADi containment probe attempts forbidden egress | Kernel denial; no CF decision or enforcement audit record |

Authorization records leave applied outcome/upstream invocation unknown: they
describe a decision, not execution. Independent counters establish the demo
execution assertion. A response observation is not a receiver gate.

Use the runbook's normal and CF-stop/start commands. Record versions, exact
activity references, counters and expected records. The journal remains best
effort; zero loss in a controlled run is not a durability guarantee.

## What must be said out loud

1. **Only configured A2A sends are governed.** These SRE agents do not call an LLM;
   MCP/LLM remain direct in the SHADi profiles. NOA Envoy covers its configured
   A2A/MCP/LLM HTTP routes in a separate demonstration.
2. **No external receiver gate.** DID/signature/membership verification remains,
   but no receiving-side CF authorization is added.
3. **No universal non-bypassability claim.** Trusted hosts and credentials are
   part of the boundary; the NOA agents are not a sandbox.
4. **Contained is not enforced.** The separate containment probe has no CF decision.
5. **No intermediate MLS termination.** Transport is host-to-host; this demo is
   not production MLS/security sign-off.
6. **Application-owned OXP publication is demo instrumentation.** It does not turn
   the reference-only CF API into a plaintext API or provide black-box tracing.

## Evidence

The mediation-core's read-only `GET /v1/audit-records` and Explorer show completed
sender authorizations and linked replies. Activity IDs and active-send IDs are
distinct. Response observations do not increment authorization decision counts.
See [request-log semantics](../specs/request-log.md) and
[live qualification](../../demos/docker-compose/noa/README.md#what-verify-proves).

## What this demo does not show

- External receiver authorization, governed MCP/LLM or group SLIM channels.
- Production semantic CE decisions, universal containment or lossless telemetry.
- Zero-change adoption for arbitrary agents, transparent route steering or MLS sign-off.
- Modify/inject; unsupported actions fail closed.
- Kubernetes qualification. Envoy remains a separate preserved adapter.

## What has to exist first

The shared CF/OXP stack, deterministic CE, identity/certificate setup and trusted
hosts were started by the [historical SRE demo commands](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/blob/6716e73/demos/docker-compose/agentbridge-sre/README.md).
Image access and local ports must be configured before rehearsing. Release
acceptance and venue/KPI obligations remain tracked separately in Beads.
