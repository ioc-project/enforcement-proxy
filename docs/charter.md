# Team Charter — Enforcement Proxy (T3)

<!-- kind: stable · source of truth: GitHub (this file) -->

> **The Cognition Fabric can watch a multi-agent system. It cannot yet change what one does.**
> Every governance capability IoC is building — CASA, Security Investigations, the Detective
> Agent — can currently observe and report, and nothing more. The Enforcement Proxy is the
> component that turns observation into control.

## Problem Statement

Multi-agent systems are being assembled from agents, external LLMs, and MCP tools that span
teams, vendors, and organizations. In these settings — IoC's explicit target of *"distributed and
gray-box scenarios where cognitive communication and control are not properties that a developer
can design for from scratch"* — nobody owns the whole system, so nobody can design safety into
it. The people who carry the risk are platform and SRE owners running enterprise MAS in
production: they are accountable for what a fleet of agents does, while holding neither the code
of every agent nor a way to intervene in an agent conversation that has begun to go wrong.

What is missing is not visibility. Traces exist, and the fabric is being built to reconstruct
trajectories from them. What is missing is a **point of control**: somewhere in the path of a
live L9 interaction that can see the message or tool call about to take effect and change the
outcome — deny it, correct it, or add to it — before it does. Absent that point, misalignment is
something you review after the fact.

## Why Now

The Cognition Fabric's own architecture makes this a blocking dependency, not a nice-to-have.
The fabric exposes three tiers of API to Cognition Engines, and the design states the constraint
plainly: the **Enforcing Cognition Fabric APIs** *"allow to block or modify tool calls, L9
messages or inject more messages in an L9 interaction. **They need the enforcement proxy to be
in-the-middle** of the agent interaction and have the ability to determine what to do
(block/modify)."*

Read that as a dependency graph and the timing argument writes itself:

| Fabric API tier | Can read MAS data | Can talk to the MAS | Can change what the MAS does | Needs this proxy in-path |
|---|---|---|---|---|
| **Analytics** | yes | no | no | no |
| **Active** | yes | yes (messages; tool calling read-only) | no | no |
| **Enforcing** | yes | yes | **yes — block / modify / inject** | **yes** |

The Enforcing tier is the only one that can act, and it is the only one that cannot exist without
us. Until this proxy is in the path, GATS — the Cognitive Governance area — ships analytics.
CASA and the Detective Investigations enforcement layer are already designed against the
Enforcing APIs; they are waiting on a component, not on a research result. Meanwhile the
substrate has arrived: Kubernetes is where production MAS deployments land, and sidecar
injection, Envoy filters, eBPF, and Cilium are all mature enough that mediating agent traffic is
an engineering exercise rather than an invention. The window is now because the consumers are
ready and the mechanism is boring.

## Alignment

- **BHAG:** Internet of Cognition (IoC).
- **Area:** Cognition Fabric for Scaling — shared with the **CF** T3 (the fabric itself:
  Cognition Store, COGS CE, trace ingestion, interaction plane) and the **OXP** T3 (cognitive
  observability, integration & enrichment). Both are part of our flow, not downstream consumers of
  it. Our contracts, however, are **only with CF** — see
  [`dependencies.md`](dependencies.md) and
  [ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
- **T3:** Enforcement Proxy — Jean, Corentin, Rafa. See
  [`team-assignments.md`](team-assignments.md).
- **Window:** **Market Making (9+ months).** This is foundational fabric infrastructure whose
  value is unlocked by the governance engines built on top of it, not a near-term serving
  deliverable.

We build the **Enforcement** node of the Cognition Fabric. Concretely, the proxy sits on the MAS
boundary as the fabric's topmost band and **mediates all L9 conversations and tool calling**. For
each mediated item it submits the L9 message or tool call through the Enforcing Cognition Fabric
APIs, receives a **`Disposition`**, and applies it. That single request-and-disposition loop is
the whole contract, and it is what makes **GATS** — the Cognitive Governance area, whose
instantiation on the fabric is the architecture we implement against — able to enforce rather
than merely observe.

The proxy **primarily enforces**. It consumes signals rather than producing judgments: reconstructed
trajectories built from the traces it emits into **CF ingestion**, and prior findings from the
**Cognition Store** that Cognition Engines publish and retrieve. Deciding *what* is acceptable
belongs to the CEs; being the place where that decision takes effect belongs to us.

Concretely, the proxy owns **two contracts against CF** and every deployment flavor implements both:
**Enforcement** (`ioc.ce.v1` — submit an item, wait for a `Disposition`) and **Tracing**
(`ioc.cf.tracing.v1` — emit correlated traces, expect nothing back). See
[`specs/ce-grpc-contract.md`](specs/ce-grpc-contract.md) and
[`specs/tracing-contract.md`](specs/tracing-contract.md).

## Scope, Assumptions & Boundaries

**In scope**

- **Mediation.** Sit in the path of L9 conversations and tool calling for in-scope MAS workloads,
  across client→agent, agent→LLM, agent→agent (A2A), and agent→MCP-server traffic.
- **The Enforcing Cognition Fabric APIs.** Serve the tier, and apply the returned `Disposition`:
  **block**, **modify**, or **inject** additional messages into an L9 interaction. Amendment and
  injection are first-class outcomes, not stretch goals — they are what the fabric's design asks
  of us.
- **Kubernetes as the primary target,** because that is where production MAS deployments run.
  The default flavor is a sidecar with an Envoy filter, with eBPF for trace propagation, plus a
  **dedicated Cilium flavor** as a target for clusters standardized on Cilium's eBPF data plane.
- **The CF Tracing contract.** Emit correlated traces for every mediated interaction into
  **Cognition Fabric ingestion** over `ioc.cf.tracing.v1`, emit-only, in both operating models. CF
  owns ingestion and trajectory reconstruction; we do not.
- **Two operating models,** so that adoption does not require owning the MAS:
  - **White-box** — the MAS application is instrumented through an **OpenTelemetry-based SDK**,
    whose spans are mapped onto the Tracing contract. Richest semantics: the SDK sees tool names,
    arguments, and intent.
  - **Black-box** — the MAS application is neither owned nor instrumented. The proxy propagates and
    emits traces itself through **eBPF or Envoy filters**. This is the gray-box case IoC
    targets, and it collapses integration effort to a deployment change, which is the single
    biggest lever on adoption.
- **An SDK-based alternative for development and testing,** where interceptor SDKs stand in for
  the sidecar, Envoy filter, and eBPF entirely. Same mediation and the same `Disposition` loop,
  in-process, with no cluster. We treat this as an **adoption accelerator**: it turns a first
  encounter with enforcement from a Kubernetes exercise into an import, and it is how design
  partners and demos will meet the proxy first.
- **Evidence.** One auditable record per mediated interaction, trace-correlated, showing what was
  submitted, what disposition came back, and what was applied.

**Out of scope**

- **Authoring Cognition Engines.** We serve the Enforcing tier; CASA, Security Detections,
  Security Investigations, and the Detective Agent CEs are built by their own teams.
- **The Analytics and Active tiers.** They do not require an in-path component, so they are not
  ours to build — though our trace propagation feeds what Analytics exposes.
- **TLS interception, HTTP `CONNECT`, and non-HTTP protocols.** Each needs explicit design before
  it can be claimed.
- **Bypass prevention.** A workload that can route around the proxy is not enforced. Making that
  impossible is a distinct problem from mediating traffic that does arrive.

**Assumptions & boundaries**

- The Enforcing Cognition Fabric API contract — the shape of the submitted item and of the
  returned `Disposition` — is not yet specified. We assume we are the team that specifies it,
  with the CF and CE teams as reviewers. This is the largest open item in the charter. The same is
  true of the Tracing contract, `ioc.cf.tracing.v1`.
- **CF owns trace ingestion and trajectory reconstruction; we emit into it.** The Tracing contract is
  emit-only, so how trajectory context comes back to the enforcement path is open
  (`ioc-scaling-enforcement-proxy-m5z`). The Cognition Store owns CE findings; we read them. We do
  not duplicate either.
- **OXP is not a dependency of this T3.** It is a peer team in the Area, but the proxy's
  observability obligation is discharged against CF
  ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
- L9 message semantics come from the L9 T3. We mediate L9 interactions without owning their
  schema.
- "All communication" means all configured, in-scope application traffic. The proxy's guarantees
  hold for traffic that traverses it, and are silent about traffic that does not.
- Enforcement adds latency to a live agent conversation. The budget for that is a design
  constraint on every decision we make, not an afterthought to be measured later.

## Ideal Customer Profile (ICP)

**Target personas**

- **Platform / SRE owners of enterprise MAS** (primary) — accountable for agent fleets in
  production on Kubernetes, typically in regulated or security-conscious organizations. They
  cannot modify most of the agents they are responsible for. Technographic profile: Kubernetes,
  Istio or Cilium, an existing OpenTelemetry pipeline.
- **Governance and security engineering teams** — the direct consumers of the Enforcing tier,
  building or operating CASA and Security CEs. They need a control point to attach to.
- **Personal- and product-agent developers** (secondary) — own their agent code, want guardrails
  during development, and will not stand up a cluster to get them. This persona is why the SDK
  path exists.

**Current market understanding**

MAS deployments are moving from single-owner prototypes to composed systems that cross vendor and
organizational lines, which is exactly where the gray-box assumption bites. Guardrails today are
overwhelmingly *in-agent*: prompt-level or framework-level checks that a cooperating developer
adds. That model fails the moment you do not own the agent — and increasingly, you do not.
Enforcement is moving to the infrastructure boundary for the same reason network policy did.

**Use cases** (from the IoC portfolio)

- **Personal agents on a shared intent** — e.g. booking a trip within policy, where several
  agents must stay aligned on one goal and off-intent actions must not take effect.
- **Multi-domain SRE triage** — specialized agents composed across vendors, where a
  data-boundary breach or a write to production must be stopped mid-conversation.
- **Healthcare operations with data-privacy constraints** — where the acceptable action depends
  on collective context the fabric holds, and a wrong disclosure cannot be un-sent.

**Customer research insights**

Design-partner engagement is the T3's biggest evidence gap. Which end-to-end demos and which
partner use cases prove these KPIs is tracked as an open discussion — see
[`discussions.md`](discussions.md).

## Goals

The state of the world that means this effort has won:

1. **The Enforcing tier is real.** A Cognition Engine can block, modify, or inject into a live L9
   interaction through the Enforcing Cognition Fabric APIs, and the change takes effect. GATS
   enforces instead of reporting.
2. **Mediation is complete for in-scope traffic.** All configured L9 conversations and tool
   calling for a MAS traverse the proxy and are subject to a disposition.
3. **Enforcement does not require owning the MAS.** A black-box, uninstrumented MAS on
   Kubernetes gets mediation and trace propagation into CF ingestion from a deployment change alone.
4. **Getting to first enforcement is cheap.** A developer reaches a working mediated interaction
   through the interceptor SDK without a cluster, and the same `Disposition` contract carries
   over unchanged when they move to Kubernetes.
5. **Every disposition is auditable.** For any mediated interaction, the record shows what was
   submitted, what came back, what was applied, and — for a block — that the upstream call never
   happened.
6. **The proxy is a fabric citizen.** It feeds CF ingestion, and consumes the trajectories and
   Cognition Store findings the fabric builds from it, rather than re-deriving context the fabric
   already holds.

## KPIs

| Metric | Baseline | Target | Time frame |
| --- | --- | --- | --- |
| **Mediation coverage** — % of configured in-scope L9 conversations and tool calls that traverse the proxy and receive a disposition | 0% (no implementation) | 100% of configured in-scope traffic in the reference MAS | Dec 2026 (prototype) |
| **Disposition fidelity** — % of returned dispositions correctly applied, including `modify` and `inject`, verified against the audit record | 0% | 100% on the demo scenario; no silent failures | Dec 2026 |
| **Added latency on the enforcement path** — p95 overhead of mediation plus one CE disposition | 0 (nothing in path) | _(confirm with Area leads)_ | Dec 2026 |
| **Trace completeness in CF** — % of mediated interactions that arrive at CF ingestion correlated end-to-end, reported separately for white-box and black-box | 0% | ≥95% black-box, 100% white-box, in the reference MAS | Dec 2026 |
| **Time to first enforcement** — elapsed time for a new adopter to reach a mediated interaction with a disposition applied, via the SDK path | n/a | under 30 minutes from a clean checkout | Dec 2026 |
| **Enforcing-tier consumers** — distinct CEs exercising block / modify / inject in an integration environment | 0 | ≥1 (target: CASA or Detective Investigations) | Dec 2026 |

Targets marked _(confirm)_ are owned by Area leads and tracked as
`ioc-scaling-enforcement-proxy-j5d`. The route to these numbers is the roadmap: the P1 epics
establish mediation, the `Disposition` contract, trace propagation in both operating models, and
fabric signal consumption; the delivery plan lands a working prototype and demo in early
December 2026. See [`roadmap.md`](roadmap.md).

## Blast Radius

The proxy sits in the path of live agent conversations, and it is now allowed to *change* them.
That widens the blast radius beyond what a pure allow/block component would carry.

**If it succeeds:** IoC gains the control point its entire governance tier is designed against.
Guardrails become deployable rather than developer-dependent, and MAS can be run in
gray-box, cross-vendor settings by organizations that could not otherwise accept the risk.

**If it fails or is wrong:** four distinct failure modes, in rough order of severity.

1. **A wrong modification.** Amendment and injection mean a bug can put words into an agent
   conversation that no participant said. This is qualitatively worse than a wrong block: it is
   silent, it corrupts the trajectory CF reconstructs, and it can be laundered into the
   Cognition Store as a finding built on falsified input.
2. **A false block** breaks legitimate coordination, and a MAS that stalls under enforcement will
   have enforcement switched off.
3. **Missed mediation** lets unsafe or misaligned interactions through while the audit record
   claims coverage — worse than no enforcement, because it is trusted.
4. **A bypassable path** undermines every guarantee layered above it, including guarantees other
   teams have already promised on our behalf.

Correctness of applied dispositions, non-bypassability, and latency discipline are therefore
first-order engineering concerns, and the audit record is the mechanism that makes all three
falsifiable.

## Optionality

Plausible graduation paths from this work:

- **The Enforcing Cognition Fabric API contract as a reusable standard** — if the
  submit/`Disposition` shape holds across CEs and data paths, it becomes the interface any future
  in-path component in IoC implements.
- **The interceptor SDK as a product surface of its own.** It is scoped here as a dev/test path
  and an adoption accelerator, but a cooperative in-process enforcement library that ships with
  agent frameworks is a plausible standalone offering, and the one most likely to reach
  developers first.
- **The Cilium flavor as a platform integration** — enforcement as a property of the cluster's
  data plane rather than of a per-workload sidecar.
- **A general MAS mediation layer** beyond governance: the same in-path position serves
  accelerator CEs, cost controls, and cross-org trust brokering.
- **Enterprise reference implementations and design-partner engagements**, each of which the IoC
  portfolio treats as a candidate T3 in its own right.

## Outcome / Exit Condition

**Continue** while the proxy is the credible in-path component for the Cognition Fabric's
Enforcing tier and its consumers are still building against it.

**Pivot** if the fabric moves enforcement out of the path — for example if CEs gain the ability
to act through the Active tier, or if enforcement migrates into the L9 runtime itself. Our
mediation and trace-propagation work would then serve observability rather than control.

**Split** if the two data paths diverge enough to warrant separate teams: the Kubernetes flavors
(sidecar, Envoy, eBPF, Cilium) are an infrastructure problem, while the interceptor SDK is a
developer-experience problem with per-language cost.

**Succeed** when a Cognition Engine blocks, modifies, or injects into a live L9 interaction in a
production MAS the team does not own, the change takes effect, and the whole exchange is
reconstructable end-to-end from what we emitted into CF.

**Stop** if enforcement is better absorbed by another IoC component — most plausibly the L9
runtime or CF itself — or if the Enforcing tier is dropped from the fabric's design.
