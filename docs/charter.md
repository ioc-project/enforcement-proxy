# Team Charter — Enforcement Proxy (T3)

<!-- kind: stable · source of truth: GitHub (this file) -->

> **The Cognition Fabric can watch a multi-agent system. It cannot yet change what one does.**
> Every governance capability IoC is building — CASA, Security Investigations, the Detective
> Agent — can observe and report, and nothing more. This proxy turns observation into control.

## Problem Statement

Multi-agent systems are assembled from agents, external LLMs, and MCP tools spanning teams, vendors,
and organizations — IoC's explicit target of *"distributed and gray-box scenarios where cognitive
communication and control are not properties that a developer can design for from scratch."* Nobody
owns the whole system, so nobody can design safety into it. The risk lands on platform and SRE
owners running enterprise MAS in production: accountable for what a fleet of agents does, holding
neither the code of every agent nor any way to intervene in a conversation going wrong.

What is missing is not visibility — traces exist, and the fabric reconstructs trajectories from
them. What is missing is a **point of control**: somewhere in the path of a live L9 interaction that
can see the message or tool call about to take effect and change the outcome — deny it, correct it,
or add to it — *before* it does. Absent that point, misalignment is something you review afterwards.

## Why Now

The fabric's architecture makes this a blocking dependency. The **Enforcing Cognition Fabric APIs**
*"allow to block or modify tool calls, L9 messages or inject more messages in an L9 interaction.
**They need the enforcement proxy to be in-the-middle** of the agent interaction and have the ability
to determine what to do (block/modify)."* As a dependency graph:

| Fabric API tier | Reads MAS data | Talks to the MAS | Changes what the MAS does | Needs this proxy in-path |
|---|---|---|---|---|
| **Analytics** | yes | no | no | no |
| **Active** | yes | yes (messages; tool calling read-only) | no | no |
| **Enforcing** | yes | yes | **yes — block / modify / inject** | **yes** |

Enforcing is the only tier that can act, and the only one that cannot exist without us. Until the
proxy is in path, GATS — the Cognitive Governance area — ships analytics. CASA and the Detective
Investigations enforcement layer are already designed against these APIs: they wait on a component,
not a research result.

The substrate has arrived. Kubernetes is where production MAS land, and sidecar injection, Envoy
filters, eBPF, and Cilium are mature enough that mediating agent traffic is an engineering exercise
rather than an invention. **The window is now because the consumers are ready and the mechanism is
boring.**

## Alignment

- **BHAG:** Internet of Cognition (IoC).
- **Area:** Cognition Fabric for Scaling — shared with the **CF** T3 (the fabric itself: Cognition
  Store, COGS CE, trace ingestion, interaction plane) and the **OXP** T3 (cognitive observability,
  integration & enrichment). Both are part of our flow, not downstream consumers of it; our
  contracts are **only with CF** ([`dependencies.md`](dependencies.md),
  [ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
- **T3:** Enforcement Proxy — Jean, Corentin, Rafa ([`team-assignments.md`](team-assignments.md)).
- **Window:** **Market Making (9+ months)** — foundational fabric infrastructure whose value is
  unlocked by the governance engines built on it, not a near-term serving deliverable.

We build the **Enforcement** node of the Cognition Fabric. It runs in the agent pod on the MAS
boundary, mediates all in-scope L9 conversations and tool calling, submits each item to the Enforcing
CF APIs, and applies the returned **`Disposition`**. That one request-and-disposition loop is the
whole contract, and it is what lets **GATS** enforce rather than merely observe.

The proxy owns exactly **two outbound contracts, both against CF** — **Enforcement** (`ioc.cf.enforcement.v1`:
submit, wait for a `Disposition`) and **Tracing** (`ioc.cf.tracing.v1`: emit-only). It has no inbound
contract and no fabric read path. Detail in [`architecture.md`](architecture.md),
[`specs/enforcement-contract.md`](specs/enforcement-contract.md),
[`specs/tracing-contract.md`](specs/tracing-contract.md).

## Scope, Assumptions & Boundaries

**In scope**

- **Mediation** across five HTTP paths: client→agent, agent→LLM, agent→agent (A2A), agent→MCP-server,
  agent→TOOLS within the MAS.
- **Serving the Enforcing CF APIs** and applying the `Disposition`. `modify` and `inject` remain
  **first-class outcomes of the target architecture** — they are what the fabric's design asks of us
  — but they are **deferred out of the initial delivery**, which targets `allow` and `block` and
  revisits the other two once those milestones are reached
  ([decision 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md), 2026-08-12).
  *Superseded wording: "`modify` and `inject` are first-class outcomes, not stretch goals."*
- **Kubernetes as the primary production substrate**, served by the sidecar + Envoy Go HTTP filter;
  also eBPF and a **dedicated Cilium flavor**. Traffic arrives **transparently or by delegation**;
  transparent is required for black-box MAS. *Superseded wording, kept per* retire, don't delete
  *— read "Default flavor: sidecar + Envoy Go HTTP filter" until 2026-08-31, when
  [decision 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) moved defaulthood to the
  **AgentBridge**. Kubernetes' standing as the primary production substrate is unchanged; these were
  always two claims in one sentence.*
- **eBPF is additive, never a required or alternative mediation mechanism — and it is consumed, never
  loaded.** On the sidecar flavor above, the Envoy Go HTTP filter plus the Wasm `traceparent` injector
  already satisfy mediation and black-box trace propagation on their own. The proxy may *read*
  eBPF-derived signal that the cluster's own tooling already produces, to deepen process discovery,
  but since [decision 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)
  (2026-08-28) it **ships no privileged eBPF loader**: no DaemonSet of its own, no `CAP_BPF` request,
  no kernel-version commitment. It must never fail to start or refuse to mediate for lack of eBPF
  signal, which is now the ordinary case rather than a degradation. The dedicated Cilium flavor's ability to mediate — rather than only
  propagate traces — is a **target** design, not yet confirmed (`ioc-scaling-enforcement-proxy-gxf`);
  if it cannot, Kubernetes + Cilium clusters still require the per-workload sidecar for enforcement.
  See [`architecture.md`](architecture.md#deployment-environments-constraints-and-degradation-modes)
  for the full breakdown.
- **A container-supervisor flavor for MAS that run without Kubernetes** — compose on a single host,
  edge, air-gapped, design-partner evaluation. A supervisor runs as PID 1 inside the agent's
  container, owns the agent process, and mediates it. It costs an **image change rather than a code
  change**, which keeps the workload black-box while asking only that the image be rebuildable, and
  it is one binary for a MAS of any language mix. It intercepts **transparently only** — a
  network-namespace redirect the child cannot bypass — so it also requires an **added capability at
  container start**, and where a host refuses that capability the flavor is unavailable rather than
  degraded to a bypassable mode
  ([decision 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md), 2026-08-28).
- **Mediation of MAS traffic carried over SLIM, through the AgentBridge — the default flavor** since
  2026-08-31 ([decision 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md)) and December's
  lead deliverable. L9 group episodes, A2A over SLIMRPC, and MCP over SLIM. The proxy is a
  first-class SLIM endpoint that terminates sessions on both sides and relays, because SLIM's
  end-to-end MLS encryption makes every network position payload-blind. This is the first non-HTTP
  transport we mediate, and it is in scope because **L9 names "A2A over SLIM" as its exemplar
  transport** ([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md),
  [`specs/slim-mediation.md`](specs/slim-mediation.md)). *Called the "SLIM mediation endpoint" until
  2026-08-31 ([decision 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)).*
  **Its coverage stops at SLIM:** an agent's HTTPS call to an external model provider never enters a
  SLIM session, so it is not mediated by this flavor, no composed HTTP position is supported alongside
  it, and complete configured-path coverage for a SLIM MAS is **not claimed**
  ([decision 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md),
  2026-08-28). **The terminate-and-relay premise is verified, not merely cited** — checked against
  SLIM's shipped source on 2026-09-02
  ([decision 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md)), which also found
  that the *non-bypassability* of this flavor rests on a SLIM subscription ACL that could not be found
  shipped, so that claim is **contingent until AGNTCY confirms it** (`-t5u`). **Two mediation modes**
  since the same day ([decision 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)): the
  **relay** above is the default and December's, and a **Hosted AgentBridge** — mediation in-process
  inside AGNTCY's `agentbridge`, above MLS, so the confidentiality trade does not arise — is committed
  scope **after December**, gated on AGNTCY publishing a seam it does not publish today (`P11`). The
  hosted mode is **cooperative**, so read the *default flavor* claim above as referring to the relay.
- **An optional containment layer beside the AgentBridge** — a kernel-enforced egress allow-list plus
  a single userspace exit gate, off by default, with AGNTCY SHADI's `shadi_sandbox` as its first
  implementation ([decision 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md),
  2026-08-31). **It contains; it does not mediate.** It never terminates TLS, so the uncovered
  agent-to-LLM leg above stays uncovered, unrecorded and uncounted — what changes is that where the
  layer is deployed, that leg is no longer *unconstrained*. TCP only, Linux and macOS only. Read it
  against *Bypass prevention* under **Out of scope** below, which it narrows without resolving.
  **Its optionality is verified, not assumed** ([decision 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md),
  2026-09-02): a first-class SLIM application mediates with SLIM alone, so nothing in the mediation
  path needs the sandbox. Two refinements from the same verification — it also narrows the *ungoverned
  SLIM node* reach, which is an argument to deploy it and not a coverage claim; and it is **required**
  rather than optional in the **Hosted AgentBridge** mode, by SHADI's own constraint rather than ours
  ([decision 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)).
- **The CF Tracing contract** — emit correlated traces per mediated interaction into CF ingestion over
  `ioc.cf.tracing.v1`, emit-only, in both operating models. CF owns ingestion and trajectory
  reconstruction; we do not. **Not a December deliverable since 2026-08-31**
  ([decision 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)): the
  whole tracing workstream — the contract spec included — left the December prototype, which carries
  **one** CF contract rather than two. It is committed scope with no date, on the same *deferred, not
  dropped* terms as `modify` and `inject`. What survives in December is `trace_id` in the
  **Enforcement** request, which is the join key and a field of that contract, not this one.
- **Two operating models,** so adoption never requires owning the MAS. **The December prototype cannot
  demonstrate the difference between them**, because the two differ by exactly one thing — who
  produces the trace — and tracing left December
  ([decision 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)).
  Black-box **mediation** ships and remains the adoption argument below; black-box **tracing** does
  not. **White-box:** the MAS is
  instrumented via an **OpenTelemetry-based SDK** mapped onto the Tracing contract — richest
  semantics (tool names, arguments, intent). **Black-box:** the MAS is neither owned nor instrumented
  and the proxy propagates and emits traces itself via the **Envoy filter and Wasm injector** — the
  gray-box case IoC targets, collapsing integration to a deployment change, the biggest lever on
  adoption. *(Read "eBPF or Envoy filters" here until 2026-08-28; eBPF is consumed rather than loaded
  since [decision 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md), so it
  enriches this path but does not carry it.)*
- **An SDK path for dev and test,** where interceptor SDKs replace the sidecar, Envoy filter, and
  eBPF entirely: same mediation and `Disposition` loop, in-process, no cluster. An **adoption
  accelerator** — a first encounter with enforcement becomes an import rather than a Kubernetes
  exercise, and it is how design partners and demos meet the proxy first.
- **Evidence** — one auditable, trace-correlated record per mediated interaction: submitted form,
  disposition, applied form. **Since 2026-08-31 this is the December prototype's *only* evidence
  surface** ([decision 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)):
  with nothing emitted to CF ingestion, the audit record is what makes a demonstrated `block`
  falsifiable rather than asserted.

**In scope is not the same as in December.** Everything above is committed scope, but the flavors are
sequenced. The **December 2026 prototype carries three**, and since 2026-08-31 the **AgentBridge
leads them**: the AgentBridge (SLIM), Kubernetes (sidecar + Envoy), and the container supervisor.
**Cilium is January 2027.** The **interceptor SDK path is
planned but unscheduled.**

*Superseded ordering, kept per* retire, don't delete *— read "Kubernetes (sidecar + Envoy), the
container supervisor, and the **SLIM mediation endpoint**" until 2026-08-31, when
[decision 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) made the AgentBridge the
default flavor and December's lead deliverable. **The flavor set, the bars and the 2026-12-15 date are
all unchanged** — only the order is. But read it deliberately: leading with the AgentBridge puts the
project's only external dependency (AGNTCY, `P9`, `-8gt`, no engagement opened) on the **lead**
deliverable rather than the third of three, which concentrates the December risk rather than adding
to the December scope.* Each of the three carries a **narrowed December bar** rather than its full
target scope — SLIM in particular is point-to-point and SLIMRPC only, with group channels deferred —
and that bar, not the flavor count, is what holds the 2026-12-15 date. **The eBPF black-box trace path
was a December deliverable and is not one any more**, removed 2026-08-28 by
[decision 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md): propagation needs a
loaded program, the proxy ships no loader, and there is no passive form of it. *Superseded wording,
kept per retire-don't-delete: "…plus the **eBPF black-box trace path**, which is a December deliverable
without being a flavor."* Read
[`roadmap.md`](roadmap.md) for the dated version and
[decision 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) for the bar;
nothing here is descoped (2026-08-14).

*Retired 2026-07-30 wording, kept per* retire, don't delete *— superseded 2026-08-14 by
[decision 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md):* "The
**December 2026 prototype carries two**: Kubernetes (sidecar + Envoy) and the container supervisor.
**SLIM and Cilium are January 2027.**" *Pulling SLIM forward is a real increase in what the T3 commits
to by December, against an external dependency (AGNTCY, `P9`) with no engagement opened — the mirror
of the reduction [decision 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md) made,
and it should be read as deliberately.*

**Out of scope**

- **Authoring Cognition Engines** — CASA, Security Detections, Security Investigations, and the
  Detective Agent CEs are built by their own teams; we serve the tier.
- **The Analytics and Active tiers** — neither needs an in-path component, though our trace
  propagation feeds what Analytics exposes.
- **TLS interception, HTTP `CONNECT`, and non-HTTP protocols other than SLIM** — each needs explicit
  design first. **SLIM is no longer among them**: its design is
  [ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md) and
  [`specs/slim-mediation.md`](specs/slim-mediation.md). Every other non-HTTP transport stays deferred
  on the same terms as before.
- **Bypass prevention** — a workload that can route around the proxy is not enforced; making that
  impossible is a distinct problem from mediating traffic that arrives. **Narrowed, not lifted,
  2026-08-31** by [decision 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md):
  the optional containment layer bounds *where* an unmediated call can go, on the AgentBridge flavor,
  on Linux and macOS, for TCP. It does not make that call mediated, and it produces no record of it.
  Containment and bypass prevention are adjacent and not the same problem; the general question stays
  out of scope and open (`ioc-scaling-enforcement-proxy-4fo`).

**Assumptions & boundaries**

- **Neither contract is unspecified any more, and the assumption about *who* specifies them was
  wrong.** *Superseded wording, kept per* retire, don't delete *— read "**Both contracts are
  unspecified,** and we assume we specify them — the submitted item and `Disposition`, and
  `ioc.cf.tracing.v1` — with the CF and CE teams as reviewers. **Largest open item in this charter.**"
  until 2026-09-04.* Both now exist, from opposite directions:
  **`ioc.cf.enforcement.v1` was published by CF**, not by us — it ships in
  `github.com/cisco-eti/ioc-scale-cfn-svc`, pinned in `backend/go.mod` at 2026-08-21, and
  `backend/pkg/cfenforcement` already calls `Enforcement.GetDisposition` against it
  ([`dependencies.md`](dependencies.md) P3). **`ioc.cf.tracing.v1` we did write**, and it sits
  unmerged (P2). So the reviewer/author roles inverted on the contract that matters for December, and
  the open item is no longer *specification* but **four fields absent from a published `v1`** —
  `workspace_id`, an item-level key, the deciding CE's identity, and the transport discriminator —
  plus the `extra` key registry, which is ours alone and blocked by nobody. Amending a shipped `v1`
  after six adapters generate against it is the real cost now, so raising those gaps early is the
  live concern ([`specs/enforcement-contract.md`](specs/enforcement-contract.md)).
- **The proxy has no fabric read path.** It submits what it mediated and emits what it applied; CF
  attaches trajectory context server-side before a CE sees the item, and the CEs — not the proxy —
  read the Cognition Store. This keeps trajectory-lookup latency off the live path.
- **OXP is not a dependency** — an Area peer only; our observability obligation is discharged against
  CF ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
- **L9 semantics come from the L9 T3.** We mediate L9 interactions without owning their schema.
- **SLIM is an external dependency**, owned by AGNTCY rather than by an IoC T3 — the first such
  dependency this project carries. It brings a trade we take deliberately: terminating MLS means
  governed traffic is end-to-end encrypted between each agent and the **enforcement domain** rather
  than between agents. Pending security review
  ([`dependencies.md`](dependencies.md) P9, [ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)).
- **"All communication" means all configured, in-scope traffic.** Our guarantees are silent about
  traffic that does not traverse the proxy.
- **Latency is a design constraint, not an afterthought** — buffering plus a **CF** round-trip sits on
  a live agent conversation, and CF's internal fan-out to however many Cognition Engines sits inside
  that round-trip, in a budget we do not control
  ([ADR 0015](decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).

## Ideal Customer Profile (ICP)

**Target personas**

- **Platform / SRE owners of enterprise MAS** (primary) — accountable for agent fleets in production
  on Kubernetes, typically in regulated or security-conscious organizations, and unable to modify most
  of the agents they carry the risk for. Technographics: Kubernetes, Istio or Cilium, an existing
  OpenTelemetry pipeline.
- **Governance and security engineering teams** — direct consumers of the Enforcing tier, building or
  operating CASA and Security CEs. They need a control point to attach to.
- **Personal- and product-agent developers** (secondary) — own their agent code, want guardrails in
  development, will not stand up a cluster to get them. This persona is why the SDK path exists.

**Current market understanding.** MAS are moving from single-owner prototypes to composed systems
crossing vendor and organizational lines — exactly where the gray-box assumption bites. Guardrails
today are overwhelmingly *in-agent*: prompt- or framework-level checks a cooperating developer adds.
That fails the moment you do not own the agent, and increasingly you do not. Enforcement is moving to
the infrastructure boundary for the same reason network policy did.

**Use cases** (from the IoC portfolio) — **personal agents on a shared intent**, e.g. booking a trip
within policy, where agents must stay aligned on one goal and off-intent actions must not take
effect; **multi-domain SRE triage**, agents composed across vendors, where a data-boundary breach or
a write to production must be stopped mid-conversation; **healthcare operations under data-privacy
constraints**, where the acceptable action depends on collective context the fabric holds and a wrong
disclosure cannot be un-sent.

**Customer research insights.** Design-partner engagement is the T3's biggest evidence gap: which
demos and partner use cases prove these KPIs is an open discussion
([`discussions.md`](discussions.md)).

## Goals

1. **The Enforcing tier is real.** A CE **blocks** a live L9 interaction through the Enforcing CF
   APIs and the block takes effect. GATS enforces instead of reporting. *Modifying and injecting are
   deferred to a later review, not abandoned
   ([decision 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)).*
2. **Mediation is complete for in-scope traffic.** Every configured L9 conversation and tool call
   traverses the proxy and receives a disposition.
3. **Enforcement does not require owning the MAS.** A black-box, uninstrumented MAS on Kubernetes
   gets mediation and trace propagation into CF ingestion from a deployment change alone.
4. **First enforcement is cheap.** A developer reaches a mediated interaction through the interceptor
   SDK with no cluster, and the same `Disposition` contract carries over unchanged on Kubernetes.
5. **Every disposition is auditable.** The record shows what was submitted, what came back, what was
   applied, and — for a block — that the upstream call never happened.
6. **The proxy is a fabric citizen.** It stays inside its two outbound contracts: feeding CF
   ingestion and applying what the Enforcing tier returns, without re-deriving or reaching into
   context the fabric already holds.

## KPIs

| Metric | Baseline | Target | Time frame |
| --- | --- | --- | --- |
| **Mediation coverage** — % of configured in-scope L9 conversations and tool calls that traverse the proxy and receive a disposition | 0% (no implementation) | 100% of configured in-scope traffic in the reference MAS, **measured against the December bar** — the three December flavors at the scope [decision 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) sets, which **excludes L9 group episodes over SLIM** (`-02j.2`, deferred) and, since 2026-08-28, **excludes agent-to-LLM HTTPS wherever the SLIM flavor is the mediating position** ([decision 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)). **The optional containment layer does not add to this number** ([decision 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)): a contained call receives no disposition, so it is not coverage | Dec 2026 (prototype) |
| **Disposition fidelity** — % of returned dispositions correctly applied, verified against the audit record. Scope for Dec 2026 is `allow` and `block`; a disposition the build cannot apply must fail explicitly rather than downgrade | 0% | 100% on the demo scenario; no silent failures | Dec 2026 |
| **Added latency on the enforcement path** — p95 overhead of buffering, mediation, and one **CF** round-trip returning a `Disposition`. Since [ADR 0015](decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) this is a CF-side **aggregate** — CF selects, invokes and aggregates the CEs, so the measure is not one CE's verdict latency and is not ours to decompose | 0 (nothing in path) | _(confirm with Area leads — `ioc-scaling-enforcement-proxy-j5d`, sized by `-2my.6`)_ | Dec 2026 |
| **Time to first enforcement** — elapsed time for a new adopter to reach a mediated interaction with a disposition applied, via the SDK path | n/a | under 30 minutes from a clean checkout | **Not Dec 2026** — this metric rides the interceptor SDK (`ifh`), unscheduled since 2026-07-30. Until it has a date, the fastest December path is rebasing an agent image onto the container supervisor (`df5`), which is not measured against the 30-minute target |
| **Enforcing-tier consumers** — distinct CEs exercising `block` in an integration environment | 0 | ≥1 (target: CASA or Detective Investigations) | Dec 2026 |

### Retired targets

Kept per *retire, don't delete*, so the reduction in commitment is visible rather than quietly
edited away. Retired 2026-08-12 by
[decision 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md), which defers
`modify` and `inject` out of the initial delivery.

| Retired metric wording | Retired target | Why |
| --- | --- | --- |
| **Trace completeness in CF** — "% of mediated interactions arriving at CF ingestion correlated end-to-end, reported separately per operating model" | ≥95% black-box, 100% white-box in the reference MAS, Dec 2026 | Retired 2026-08-31 by [decision 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md): the whole tracing workstream left December, the contract spec included, so nothing is emitted to CF ingestion in the prototype and there is no quantity to measure. It also cannot be *"reported separately per operating model"* — with no tracing, the white-box/black-box distinction has nothing to show. Returns when tracing is scheduled. |
| **Disposition fidelity** — "…including `modify` and `inject`, verified against the audit record" | 100% on the demo scenario, Dec 2026 | The December build applies `allow` and `block` only, so fidelity cannot be measured against dispositions it does not implement. |
| **Enforcing-tier consumers** — "distinct CEs exercising block / **modify** / **inject**" | ≥1 CE exercising all three, Dec 2026 | Same deferral. A CE exercising `block` satisfies the re-targeted metric. |

Both return to the table when the deferral is lifted. **This is a real reduction in what the T3
commits to by December** and is owned by whoever owns these targets
(`ioc-scaling-enforcement-proxy-j5d`).

**The commitment has since moved the other way too.** This section records only reductions, so read it
with [decision 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)
(2026-08-14), which **increased** what December carries — from two deployment flavors to three, adding
the SLIM mediation endpoint, plus the eBPF trace path — against the same 2026-12-15 date, held by
narrowing each flavor's bar. Nothing above is retired by it, but no KPI in the table above was sized
for three flavors, and the same owner (`ioc-scaling-enforcement-proxy-j5d`) carries both directions.

**And back again, in part.** [Decision 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)
(2026-08-28) took the **eBPF trace path back out of December** — the proxy ships no privileged eBPF
loader, so propagation has no passive form. The three-flavor increase stands; the eBPF clause in the
sentence above does not. This bore on **Trace completeness in CF**, whose ≥95% black-box target was
then carried by the Envoy filter and Wasm injector alone. *Overtaken 2026-08-31 by
[decision 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md), which
removed the rest of tracing from December and retired that metric outright — see the row added above.
0018 was the first half of one reduction, not a standalone trim.* Same owner
(`ioc-scaling-enforcement-proxy-j5d`).

**Read the five together.** Three decisions have reduced what December carries —
[0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md) (`modify`/`inject`),
[0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) (the eBPF trace path) and
[0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) (tracing entirely)
— while [0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) added a
flavor and [0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) re-ordered the set onto its
riskiest member. The December commitment has changed in kind rather than in size: **narrow and deep
rather than broad** — one CF contract, three flavors, `allow` and `block`, evidence from the audit
record. **No KPI in the table above was sized for that shape**, and the same owner
(`ioc-scaling-enforcement-proxy-j5d`) carries every direction.

Targets marked _(confirm)_ are owned by Area leads (`ioc-scaling-enforcement-proxy-j5d`). The route
to these numbers is the roadmap: P1 epics establish mediation, both CF contracts, and trace
propagation in both operating models, landing a prototype and demo in mid-December 2026
([`roadmap.md`](roadmap.md)).

## Blast Radius

The proxy sits in the path of live agent conversations and is allowed to *change* them — a wider
blast radius than a pure allow/block component carries. **Until the `modify` / `inject` deferral is
lifted ([decision 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)) it is a pure
allow/block component**, so the wider radius below describes the target state rather than the initial
delivery. The narrower interim is a smaller early risk, not a change of direction.

**If it succeeds:** IoC gains the control point its entire governance tier is designed against.
Guardrails become deployable rather than developer-dependent, and MAS can run in gray-box,
cross-vendor settings by organizations that could not otherwise accept the risk.

**If it fails or is wrong** — four failure modes, roughly by severity:

1. **A wrong modification.** A bug can put words into an agent conversation that no participant said
   — silent, corrupting the trajectory CF reconstructs, and launderable into the Cognition Store as
   a finding built on falsified input.
2. **A false block** breaks legitimate coordination, and a MAS that stalls under enforcement gets
   enforcement switched off.
3. **Missed mediation** lets unsafe interactions through while the record claims coverage — worse
   than no enforcement, because it is trusted.
4. **A bypassable path** undermines every guarantee layered above it, including guarantees other
   teams have promised on our behalf. The optional containment layer
   ([decision 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)) bounds how
   far such a path can reach on the AgentBridge flavor, without closing it.

Correctness of applied dispositions, non-bypassability, and latency discipline are therefore
first-order engineering concerns, and the evidence record is what makes all three falsifiable.

## Optionality

- **The Enforcement contract as a reusable standard** — if the submit/`Disposition` shape holds
  across CEs and data paths, it becomes the interface any future in-path IoC component implements.
- **The interceptor SDK as a product surface of its own** — scoped here as a dev/test path, but a
  cooperative in-process enforcement library shipping with agent frameworks is a plausible
  standalone offering, and the one most likely to reach developers first.
- **The Cilium flavor as a platform integration** — enforcement as a property of the cluster data
  plane rather than of a per-workload sidecar.
- **A general MAS mediation layer** beyond governance: the same in-path position serves accelerator
  CEs, cost controls, and cross-org trust brokering.
- **Mediation plus containment as one adoption story** — an in-path node that decides what an agent
  may *say*, beside a kernel-enforced gate that decides where it may *reach*
  ([decision 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). The two
  answer different halves of the question every adopter asks, and only the first is ours to build.
- **Enterprise reference implementations and design-partner engagements**, each of which the IoC
  portfolio treats as a candidate T3 in its own right.

## Outcome / Exit Condition

- **Continue** while the proxy is the credible in-path component for the Enforcing tier and its
  consumers are still building against it.
- **Pivot** if the fabric moves enforcement out of the path — CEs gaining the ability to act through
  the Active tier, or enforcement migrating into the L9 runtime. Our mediation and trace-propagation
  work would then serve observability rather than control.
- **Split** if the data paths diverge enough to warrant separate teams: the Kubernetes flavors
  (sidecar, Envoy, eBPF, Cilium) are an infrastructure problem; the interceptor SDK is a
  developer-experience problem with per-language cost. The container supervisor sits with the
  infrastructure group — it is the same mediation core packaged as an entrypoint rather than a
  sidecar.
- **Succeed** when a CE **blocks** a live L9 interaction in a production MAS the team does not own,
  the block takes effect, and the exchange is reconstructable end-to-end from what we emitted into
  CF. *Retired 2026-08-12 by [decision 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md):
  the earlier criterion read "blocks, modifies, or injects" and returns when the deferral is lifted.*
- **Stop** if enforcement is better absorbed by another IoC component — most plausibly the L9 runtime
  or CF itself — or if the Enforcing tier is dropped from the fabric's design.
