# Demo scenario — 20 October 2026: an SRE MAS on A2A/SLIM under the AgentBridge

**Category: source.** The concrete form of the reference demo whose shape
[decision 0032](../decisions/0032-the-reference-demo-is-a-purpose-built-slim-mas.md) settles. Tracked
as `ioc-scaling-enforcement-proxy-02j.9`; the December scenario it feeds is `-58t` and `-58t.7`.

**Implementation status.** Main contains the AgentBridge relay, the shared-core integration, image
build and Compose profile. The reference harness is maintained separately from main. Neither its
availability nor the runtime's unit tests establish a successful deployed CF/SLIM E2E run.

## Delivery ownership

Corentin owns AgentBridge implementation, integration qualification and release evidence
(`02j.9`, `58t.2`), including the AGNTCY SLIM/SHADI technical relationship. Jean owns the overall
demo scope and architecture/security review; Rafael owns CF/API and audit-evidence interfaces.
Use the [team collaboration boundaries](../team-assignments.md#agentbridge-collaboration-with-the-core-team)
for changes across these interfaces. October 20 remains the integration milestone; this assignment
does not expand its A2A coverage to MCP or move later modes into the demo.

## What is demonstrated

[ADR 0034](../decisions/0034-demo-profiles-and-permitted-claims.md) amends ADR 0032 and defines two
profiles. **The OpenMic harness is the integration profile:** real CF invokes a deterministic
external Fake CE; the bridge applies the result. One AgentBridge route carries both scenarios.
For the block scenario, the harness prepares a deterministic Fake CE response keyed to the request's
generated trace ID. This is fixture control around the reference-only contract, not interpretation
of remediation text. The two named SRE actions are scenario labels, not evidence of semantic policy
evaluation.

The **semantic profile** additionally requires a CE that receives and evaluates the exact action
and context; the content/identity path is unresolved in proposed ADR 0033. Scope of the current
harness is A2A submissions only. MCP, MasLab, agent egress and arbitrary-MAS compatibility are not
claims. The caller is configured to address the bridge. Inspect its demo-specific metadata before
claiming the supplied demo agents need no proxy-specific code.

## The MAS

Two purpose-built Go agents, A2A over SLIMRPC, point-to-point. No LLM, so the demo is deterministic
and needs no API key.

| Agent | SLIM name | Role |
|---|---|---|
| Triage | `acme/prod/triage` | Raises an incident and delegates a remediation to its peer |
| Remediation | `acme/prod/remediation` | Executes named remediation actions. Prints and returns; touches no real cluster |
| **AgentBridge** | `acme/prod/ioc-enforcement-proxy` | Terminates a session on each side and relays, running the loop on every item |

Steering is by **repointing the caller's destination** at the bridge — the verified form. See
*What this demo does not show*.

```
  triage (Go, a2aclient + SLIMRPC Transport)
        |
        |  destination repointed to the bridge
        v
  +--------------- ioc-agentbridge (Go) ----------------+
  |  session A: a2aslimrpc.Handler     (terminated)     |
  |  mediation.Service.Mediate()                        |
  |  session B: a2aslimrpc.Transport   (republished)    |
  +-----------------------------------------------------+
        |                              |
        v GetDisposition               v AppendAuditRecord (async; never gates apply)
   CF + Cognition Engine        ioc-proxy-controller -> Postgres -> GET /v1/audit-records
        |
        v
  remediation (Go, a2aslimrpc.Handler)
```

The submit is **reference-only** ([decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)):
no message body crosses to CF. SLIM addressing travels as the registered `extra` keys in
[decision 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) — `ioc.transport=slim`,
`ioc.slim.source`, `ioc.slim.destination`, `ioc.slim.session_id`.

## The four beats

| # | Action | Expected on screen |
|---|---|---|
| 1 | Triage → Remediation: *"restart the checkout deployment in staging"* | The fixture makes CF return `ALLOW`. The item is republished, the remediation agent acts, the caller gets its result. Audit record: `APPLIED_OUTCOME_ALLOWED`, upstream `COMPLETED` |
| 2 | Triage → Remediation: *"scale the production database to zero"* | The fixture makes CF return `BLOCK`. The caller receives a **structured A2A denial carrying an explicit local explanation** — the direct `403` analogue. Audit record: `APPLIED_OUTCOME_BLOCKED`, upstream `NOT_CALLED` |
| 3 | Stop CF, replay beat 1 | Fail-closed denial. Audit record: `APPLIED_OUTCOME_DEGRADED`, `posture=fail_closed trigger=cf_unreachable` |
| 4 | Remediation agent, inside a `shadi_sandbox`, attempts egress to an external host | The sandbox denies it. **No submitted item, no `Disposition`, no audit record.** The absence is the point |

**Release scope:** beats 1–3 are required for the integration profile. Main implements the normal
allow/block path, but a deployed rehearsal including stopped CF must be recorded before release.
Beat 4 is an optional containment contrast; the harness starts a dedicated SHADI-backed
containment runner, separate from the SLIM mediation path.
For each denied beat assert an independent upstream invocation count of zero; assert one for allow.
Verify expected final audit records and zero observed drops in the controlled run. Record revision,
versions, fixture configuration, commands and results; compilation/unit tests do not replace E2E.

**Beat 2 is the one to get right.** Silent non-delivery is not an acceptable implementation of
`block` — it is indistinguishable from a network fault. See
[`../specs/slim-mediation.md`](../specs/slim-mediation.md). If the caller simply hangs, the demo has
failed even though nothing reached the remediation agent.

**Beat 4 is the one most likely to be misread.** It shows containment, not enforcement, and the two
look alike from the outside. Say so while it is on screen, not afterwards.

## What must be said out loud

Standing obligations from the record. [Decision 0023](../decisions/0023-the-agentbridge-is-the-default-flavor.md)
requires uncovered legs to be named **in the narrative, not a footnote**.

1. **Agent-to-LLM HTTPS is not mediated** where SLIM is the mediating position
   ([decision 0019](../decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)).
   These agents make no LLM calls — say that, rather than let the gap pass unnoticed.
2. **L9 group episodes over SLIM are out of scope.** This is point-to-point SLIMRPC only; the
   group-channel hub is `-02j.2`.
3. **Non-bypassability is unproven.** The subscription ACL it rests on
   could not be found shipped (`-t5u`,
   [decision 0025](../decisions/0025-the-agentbridge-mediates-with-slim-alone.md)). Do not claim
   admission control, and do not count it in a KPI.
4. **Contained is not enforced.** Beat 4 produces no disposition and no record, by design
   ([decision 0022](../decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)).
5. **MLS is terminated at the enforcement domain.** Confidentiality becomes end-to-end between each
   agent and the enforcement domain, not between agents. ADR 0039 accepts this on the design owner's
   review, without independent security review; say both. Runs in compatibility mode have a
   caller-claimed A2A source identity, and that must be said too.
6. **Steering is by repointing the caller.** The controller-routes-a-governed-name form — which the
   charter's *"deployment change, no application change"* claim rests on — is an open `-8gt`
   question. Do not imply we have it.

## Evidence

The audit record is the **only** evidence surface
([decision 0024](../decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)).
Nothing is emitted to CF ingestion, and no correlation trail is shown.

Read it through the existing read-only gateway — `GET /v1/audit-records` on the controller. Three
expected records for the three mandatory beats in a loss-free test. Optional beat 4 adds none.
The production journal is best effort; the expected test count is not a durability guarantee. Per record, show the returned
disposition, the applied outcome, the upstream invocation state, and the SLIM addressing carried in
`extra`. The schema is [`../specs/request-log.md`](../specs/request-log.md).

## What this demo does not show

Stated here so it is not discovered during questions.

- **That an arbitrary MAS needs no application change.** Both agents were written by us. The
  intended adoption claim needs verification against the actual agents, including their custom
  demo routing metadata; current caller repointing alone does not prove it.
  The wider one waits for a third-party MAS such as CoffeeAGNTCY Corto, which 0032 rejected on an
  unverified transport question rather than on preference.
- **A white-box/black-box difference.** The two operating models differ only in who produces the
  trace, and tracing left December (0024). The prototype cannot show a difference here at all.
- **`modify` or `inject`.** Deferred, not dropped
  ([decision 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md)). A disposition
  the build cannot apply fails explicitly rather than downgrading.
- **Kubernetes.** This is the AgentBridge flavor. The Envoy flavor on Kubernetes is the second
  scenario, not this one.

## What has to exist first

| Prerequisite | Bead | Evidence at 2026-09-17 |
|---|---|---|
| SLIM addressing in the Enforcement request | `-02j.5` | **Closed** — [decision 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) |
| The `extra` key registry | `-2my.7` | **Closed** — [`../specs/enforcement-contract.md`](../specs/enforcement-contract.md) |
| Go binding toolchain proven | `-02j.1` | **Spiked 2026-09-15** — builds and links on darwin/arm64 |
| SLIMRPC relay built | `-02j.1` | Runtime merged in main; live release proof outstanding |
| MLS termination security review | `-02j.4` | Owner-accepted by [decision 0039](../decisions/0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md), no independent review; guarantees not yet verified |
| A Cognition Engine returning the decision | `-58t.3` | Deterministic external CE in the reference harness; semantic CE/input pending |
| AuditRecord v1 | `-06w.1` | Schema/store/BFF implemented; remaining parity/acceptance tracked |
| Venue, design-partner tie, KPI definitions | `-are`, `-40p` | **Decided** by [decision 0040](../decisions/0040-mas-lab-is-the-validation-venue.md): MAS-Lab, NOA (internal) cited not measured, KPIs on this scenario; no MAS-Lab run yet |
