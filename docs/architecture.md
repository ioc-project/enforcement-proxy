# Architecture

<!-- kind: source · source of truth: GitHub (this file), derived from specs/architecture.pptx -->
<!-- NOTE: specs/architecture.pptx is an EXTERNAL artifact — it has never been committed to this
     repo and is not in git history. Several ADR amendments cite it as their source. Locating it
     or committing it is tracked in Beads; do not treat the path as resolvable. -->

> **The Cognition Fabric's only in-path node. Two outbound contracts, both to CF. The proxy
> applies — it does not judge.**

The Enforcement Proxy runs beside an agent workload, mediates the L9 conversations and tool calls
that workload takes part in, and applies the `Disposition` the Enforcing Cognition Fabric APIs
return. This page is the architecture of record; the "why" behind each choice lives in
[`decisions/`](decisions/README.md).

## The picture

```mermaid
flowchart LR
  %% --- Neutral palette (no yellow): slate for the pod, teal-grey for CF, muted grey for optional ---
  classDef pod fill:#eef2f6,stroke:#51637a,stroke-width:1px,color:#1f2933
  classDef cf fill:#e9f0ee,stroke:#4a6b60,stroke-width:1px,color:#1f2933
  classDef optional fill:#f4f5f6,stroke:#9aa5b1,stroke-width:1px,color:#6b7280,stroke-dasharray:4 3
  classDef c1 fill:#e4ecf5,stroke:#3f6096,stroke-width:1.5px,color:#22304a
  classDef c2 fill:#e6eeec,stroke:#3f7a68,stroke-width:1.5px,color:#22463c

  %% Agent Runtime kept leftmost (first subgraph in an LR flow ranks left)
  subgraph POD["AI Agent Runtime (Pod / Container) — proxy in path: transparent or delegated"]
    direction TB
    workload["Agent workload<br/><i>unchanged (black-box) / with SDK (white-box)</i>"]:::pod
    proxy["<b>Enforcement Proxy</b><br/>in-path node — buffers the item,<br/>applies the Disposition<br/><i>shared core + one mediation adapter</i><br/><i>default flavor: AgentBridge</i>"]:::pod
    trace["Trace propagation<br/><i>black-box · flavor-specific</i><br/>Envoy / Wasm; eBPF consumed, never loaded"]:::optional
    workload ==>|<b>MEDIATE</b><br/>L9 conversations · tool/MCP/LLM calls<br/>in-scope paths| proxy
    proxy -.- trace
  end

  subgraph CF["IoC Cognition Fabric (CF) — peer T3: owns ingestion, trajectories, decisions"]
    direction TB
    enforcing["<b>Enforcing CF APIs</b><br/>Enforcement · ioc.cf.enforcement.v1 · req/resp<br/>allow · block<br/><i>modify · inject deferred</i>"]:::c1
    ingest["<b>CF ingestion</b> · ioc.cf.tracing.v1<br/>TraceItem stream → trajectory reconstruction"]:::c2
    ces["Cognition Engines<br/>out-of-process gRPC · decide the Disposition"]:::cf
    store[("Cognition Store")]:::optional
    enforcing --- ces
    ingest -->|trajectories| ces
    ces <-.->|Publish / Retrieve-Notify| store
  end

  %% Neutral subgraph container backgrounds (override mermaid's default pale-yellow #ffffde)
  style POD fill:#f5f7fa,stroke:#51637a,color:#1f2933
  style CF fill:#f2f6f4,stroke:#4a6b60,color:#1f2933

  %% Contract ① Enforcement — request/response on the live path
  proxy ==>|"<b>① Enforcement</b> · ioc.cf.enforcement.v1<br/>SUBMIT ▶ <i>reference, blocking</i>"| enforcing
  enforcing -.->|"<b>①</b> ◀ DISPOSITION<br/><i>allow · block</i><br/><i>modify · inject deferred</i>"| proxy
  %% Contract ② Tracing — emit-only, off the live path
  proxy ==>|"<b>② Tracing</b> · ioc.cf.tracing.v1<br/>EMIT ▶ <i>(emit-only)</i>"| ingest
  ingest -.->|"<b>②</b> ◀ IngestAck"| proxy
```

Two bands, read left to right. The **AI Agent Runtime** is where we live: the proxy sits in path next
to the agent workload — whether that workload is entirely unchanged (black-box, the case IoC actually
targets) or adopted an SDK (white-box) — and mediates the L9 conversations and tool calls it takes
part in. **CF** is a peer T3 and everything to the right of us; it owns ingestion, trajectory
reconstruction, and — through the Cognition Engines — the decisions.

## Two outbound contracts

This is the load-bearing idea. The proxy has exactly **two** contracts, both outbound, both to CF:

| # | Contract | Wire form | Direction | Carries | Inbound value |
|---|---|---|---|---|---|
| **①** | **Enforcement** | `ioc.cf.enforcement.v1` | request/response — **blocking**, on the live path | a **reference** to the mediated L9 message or tool call — identifiers, not content ([ADR 0011](decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)) | the `Disposition` |
| **②** | **Tracing** | `ioc.cf.tracing.v1` | **emit-only** — off the live path | a correlated `TraceItem` per mediated interaction | an `IngestAck` |

**There is no third contract, and neither of these two is inbound.** The `Disposition` and the
`IngestAck` are the only values that come back. Concretely:

- **CF owns ingestion, trajectories, and decisions.** The proxy emits traces; it does not
  reconstruct, store, or query them.
- **The Cognition Engines consume trajectories** from CF ingestion, and `Publish` /
  `Retrieve-Notify` findings on the **Cognition Store** so prior findings enrich the next
  submission. Both of those happen CF-side.
- **The proxy consumes neither.** Trajectory context reaches a decision because CF attaches it
  before a CE sees the submitted item — not because the proxy fetched it. That keeps the proxy thin
  and keeps trajectory-lookup latency off the live conversation path.

The proxy does not talk to OXP. See
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md),
[`specs/enforcement-contract.md`](specs/enforcement-contract.md), and
[`specs/tracing-contract.md`](specs/tracing-contract.md).

## The disposition loop

For every mediated L9 message or tool call:

1. **Mediate.** The proxy is in the path and **buffers** the item, so it is fully available before it
   takes effect. Buffering is what makes `modify` possible at all. *Corrected 2026-09-04: this step
   read "the Envoy Go HTTP filter **buffers** the item… it is also where the latency budget is spent",
   which described the sidecar flavor after ADR 0023 made the AgentBridge the default — and the
   AgentBridge has no Envoy filter.* On the **HTTP** flavors the adapter buffers the body and that is
   where a real share of the live-path budget goes; on the **AgentBridge** a SLIM message is already a
   discrete unit, so buffering costs nothing and the budget is the **CF round trip alone**.
2. **Submit.** The proxy sends a **reference** to the item through the Enforcing Cognition Fabric
   APIs — MAS, source and destination agent, trace ID — and blocks. It does not enrich
   the item from fabric state, and since
   [ADR 0011](decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) it
   does not send the content either: CF resolves that from what it has ingested. *`workspace_id` was
   agreed on 2026-08-12 and is listed in this step's history, but it is **absent from the contract CF
   published** — see [`specs/enforcement-contract.md`](specs/enforcement-contract.md) and `-2ex`.*
3. **Disposition.** The tier returns a `Disposition`, one of:
   - **allow** — forward unchanged;
   - **block** — the upstream call or message delivery does not happen, and the caller gets a clear
     denial;
   - **modify** — the item is amended, and the amended form is what takes effect;
   - **inject** — one or more additional messages are added to the L9 interaction.

   **`allow` and `block` are the initial delivery across every flavor; `modify` and `inject` are
   deferred to a later review**
   ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md), 2026-08-12). The
   per-flavor *Dispositions* sections below describe the **target** set, which is unchanged — the
   deferral is a delivery-order decision, not a narrowing of the architecture. A build that receives
   a disposition it does not implement must fail explicitly rather than downgrade.
4. **Apply.** The proxy enacts the disposition. It does not second-guess it, and it never substitutes
   one of its own: the proxy only applies
   ([ADR 0012](decisions/0012-the-proxy-only-applies-it-never-decides-locally.md)). When nothing comes
   back, it falls to a static, deployment-configured posture that does not inspect the item, and the
   record shows the outcome was applied *without* a disposition.
5. **Record.** One evidence record per mediated interaction, and the same event emitted to CF
   ingestion as a `TraceItem` sharing that trace ID — asynchronously, so it never gates step 4.

**The proxy enforces; it does not judge.** Deciding *what* is acceptable belongs to the Cognition
Engines. Being the place where that decision takes effect belongs to us. See
[ADR 0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) and
[`specs/enforcement-rules.md`](specs/enforcement-rules.md).

## How the proxy gets in path

Two independent questions: *how traffic reaches the proxy*, and *what mechanism the proxy is*.

**How traffic reaches it** — the deck's `transparent or delegated`:

- **Delegated (explicit)** — traffic is routed through the proxy on purpose. Requires the caller to
  be configurable.
- **Transparent** — the proxy is placed beside the workload and captures traffic without the caller
  targeting it. **Required for black-box MAS**, where agents cannot be reconfigured, which makes it
  the default rather than the exotic case.

**What mechanism it is** — six deployment flavors. Both contracts are identical across every one:
same `Disposition` semantics, same `ioc.cf.tracing.v1` emit.

| Flavor | Mediation adapter | Trace propagation | Target |
|---|---|---|---|
| **AgentBridge** *(default)* | A first-class SLIM application that terminates sessions on both sides and relays, moderating the governed channels — the **relay** mode, and December's. Optionally paired with the **containment layer** ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)); a second **hosted** mode is a target after December ([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)) | `traceparent` in SLIM message metadata, plus the L9 episode URN | MAS communicating over SLIM — L9 group episodes, A2A over SLIMRPC, MCP over SLIM |
| **Sidecar + Envoy filter** | Injected per-workload sidecar running an Envoy Go HTTP filter — the **Envoy filter adapter** | Envoy filter preserves/creates/forwards `traceparent`; Wasm injector adds a missing one | Kubernetes — **the primary production substrate** |
| **Container supervisor** | A supervisor running as PID 1 inside the agent's container, spawning and owning the agent process and mediating its traffic — the **supervisor adapter** | Supervisor creates/forwards `traceparent` at the container boundary | Containerized MAS **without** Kubernetes — compose, single host, edge |
| **Cilium** | Cilium's eBPF data plane as the interception point | Cilium-native flow visibility into CF ingestion | Clusters standardized on Cilium |
| **eBPF** | Host-level interception and process discovery | **Consumed, not loaded** — the proxy reads eBPF-derived signal produced by tooling it does not own ([ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)) | Kubernetes, where sidecar injection is unwanted |
| **Interceptor SDK** | In-process interception of outbound calls | In-process `traceparent` propagation | Development, testing, notebooks, demos |

The rows are ordered by delivery, not by substrate: since
[ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) the **AgentBridge is the default
flavor** — the one built, demonstrated and documented first. **Kubernetes remains the primary
production substrate**, served by the sidecar + Envoy flavor; that is a separate claim, and both hold.
Selection itself still follows from substrate rather than preference: a MAS on Kubernetes takes the
Envoy filter adapter, a containerized MAS without Kubernetes takes the supervisor adapter, a MAS on
SLIM takes the AgentBridge.

All six are architecture of record; they are not all December. The **AgentBridge**, **sidecar +
Envoy** and the **container supervisor** are the three flavors in the December 2026 prototype
— each to a narrowed bar, the AgentBridge to point-to-point and SLIMRPC only, and the supervisor
**transparent-only** ([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md)).
**No tracing is in December at all.** The eBPF black-box trace path went first — since
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) the proxy ships no
privileged eBPF loader and propagation has no passive form — which left December's black-box
correlation resting on the Envoy filter and Wasm injector alone. Then
[ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) removed that
remainder too: the **whole tracing workstream is unscheduled, the contract spec included**, so
December carries **one** CF contract and its evidence is the **audit record** alone. Every flavor
below still has a trace-propagation mechanism in the architecture of record; none of them has a date. **Cilium** is dated January 2027 and the
**interceptor SDK** is unscheduled — see [`roadmap.md`](roadmap.md) and
[ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) as amended. What makes that
sequencing safe is the shared mediation abstraction (`ioc-scaling-enforcement-proxy-8pu`): the later
flavors must reuse the core's submit-and-apply rather than reimplement it. Since 2026-08-14 that is a
stronger requirement on an earlier date — the abstraction has to be right **by SLIM**, which means it
has to cross the HTTP/non-HTTP boundary inside the December milestone rather than after it.

The **AgentBridge** is the only flavor that is not on HTTP: SLIM encrypts payloads end-to-end with
MLS, so no network position can read them, and mediation means *being a SLIM endpoint* rather than
intercepting one. Its non-bypass story is **strong in design and contingent in fact**: admission
would be decided by SLIM's own channel manager and controller rather than by packet capture, but
[ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) could not find the subscription
ACL that claim needs shipped — `agntcy/slim` #1554 describes the current state as *"any service
connected to a SLIM node can subscribe to any name without restriction"* (`-t5u`). **Mediation is
unaffected; only the rating is**, and the contingency must travel with the claim — see the
**Non-bypassability** paragraph under §1 below for the full statement. *Corrected 2026-09-04:
this sentence read "It also has a strong non-bypass story" with no contingency, 300-odd lines before
the correction, which is exactly what `CLAUDE.md`'s retired-claims list forbids.* It leads December because L9 names "A2A
over SLIM" as its exemplar transport, and because building the hardest adapter first is what makes the
shared core's transport-neutrality structural rather than aspirational
(`ioc-scaling-enforcement-proxy-8pu`). Its price is the project's only external dependency: AGNTCY,
`P9`, with no engagement yet opened (`ioc-scaling-enforcement-proxy-8gt`).

**Kubernetes is the primary production substrate** because that is where production MAS deployments
run, and the sidecar + Envoy flavor serves it at the lowest adoption cost of any flavor —
deployment-only, with no image and no code change. The **Cilium flavor** is a first-class target, not
a variant of the eBPF path — it trades a per-workload sidecar for enforcement as a property of the
cluster data plane. The **container supervisor** is the no-Kubernetes production path: it costs an
**image change rather than a code change**, so the workload stays black-box, and because it owns PID 1
it owns the child's environment, lifetime, and network namespace — the strongest non-bypass position
short of a cluster data plane. Its price is that the image must be rebuildable or rebaseable. The
**interceptor SDK** replaces the sidecar, Envoy filter, and eBPF entirely for development and testing;
because it collapses first-time setup to an import, it is also the project's **adoption accelerator**.
See [ADR 0007](decisions/0007-deployment-flavors.md),
[ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md) and
[ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md);
[`specs/traffic-paths.md`](specs/traffic-paths.md) for the five in-scope HTTP paths and
[`specs/slim-mediation.md`](specs/slim-mediation.md) for the SLIM ones.

## Components: one core, three adapters

The flavors differ far less than a six-row table suggests. Since
[ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) the **mediation
adapter is the only per-flavor component**; everything else is one implementation shared by every
deployment. What varies per flavor is exactly two things: **how traffic arrives**, and **how `block` is
expressed in the local transport**.

| Component | What it does | Per flavor? |
|---|---|---|
| **Mediation core** | buffer → submit → apply → record → emit. Transport-neutral by December, because SLIM is in it (`-qmp`, `-8pu`) | Shared |
| **Enforcement client** | Calls `Enforcement.GetDisposition` — blocking, proto-first, reference-only submit ([`specs/enforcement-contract.md`](specs/enforcement-contract.md)) | Shared |
| **Evidence writer** | One audit record per mediated item ([`specs/request-log.md`](specs/request-log.md)) | Shared |
| **Tracing emitter** | `TraceItem` → `IngestAck`, async, never gates the enforcement path ([`specs/tracing-contract.md`](specs/tracing-contract.md)) | Shared — **black-box only**; **not December** ([ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)) |
| **Trace-context handling** | W3C `traceparent` injection — Wasm filter, supervisor boundary, or SLIM metadata | Shared — **black-box only**; **not December** ([ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)) |
| **Control plane / operator** | Discovery, injection, aggregator API — bring a MAS under mediation with no application change (`-9xf`) | Shared, off the data path |
| **BFF + explorer UI** | Admin surface and the dispositions/traces console (`-3sm`) | Shared, off the data path |
| **Mediation adapter** | Terminates arrival and expresses `block` in the local transport | **The only per-flavor part** — **three named instances, two deferred slots, and one flavor with none.** See the accounting below. The AgentBridge has **two modes** since [ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md); that is a second *arrival* value, not a fourth adapter |
| **Containment layer** | Kernel-enforced egress allow-list plus a single exit gate ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)) | **Optional**, beside the AgentBridge — verified optional for the relay mode ([ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md)), **required** for the hosted one |

The two trace components are conditional on the **operating model**, never on the flavor: in
white-box the instrumented application emits through its own OpenTelemetry SDK and the proxy produces
no trace at all ([ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md)), and where
the OTel-to-`TraceItem` mapping lives is still open (`-4hf`). Neither ever gates a `Disposition`.

**Neither is in the December prototype.** Since
[ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) the whole
tracing workstream is unscheduled — the contract spec included — so December carries **one** CF
contract, Enforcement, and its evidence is the **audit record** alone. Two things follow. First,
`ioc.cf.tracing.v1` and the `traceparent` obligations remain architecture of record with no date
(ADRs [0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md),
[0003](decisions/0003-traceparent-propagation-in-scope.md)); `trace_id` also stays in the
**Enforcement** request as the join key, so what left is *emission*, not correlation identity. Second,
because the operating models differ **only** in who produces the trace, the December prototype has no
way to demonstrate a difference between them: black-box *mediation* ships and remains the adoption
argument, black-box *tracing* does not.

This structure is what bounds `-8pu`. If the adapter is the only per-flavor component then
duplication has exactly one place to occur, and it is small by construction — which does not make the
abstraction free, only reviewable.

### Six flavors, five adapter slots — and the arithmetic is deliberate

**Stated explicitly 2026-09-04**, because "one core, three adapters" is repeated across this
repository as though it were a complete accounting, and it is not. It counts the **named** adapters.
The full set:

| Flavor | Mediation adapter | Status |
|---|---|---|
| AgentBridge | **AgentBridge** | Named — [ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) |
| Sidecar + Envoy | **Envoy filter adapter** | Named |
| Container supervisor | **Supervisor adapter** | Named |
| Kubernetes + Cilium | "the Cilium adapter" | **Deferred slot** — unnamed, gated on `-gxf`/`-edg.1` |
| Interceptor SDK | the interceptor SDK's own | **Deferred slot** — unnamed, `-ifh` unscheduled |
| **eBPF** | **none** | **No adapter, and none is planned** |

So: **three named + two deferred = five slots for six flavors.** ADR 0021 says as much — *"the Cilium
adapter and the interceptor SDK are the two remaining slots, deferred by 0016"* — but it does not say
what happens to the sixth, and neither did anything else until this paragraph.

**eBPF has no mediation adapter because it has nothing for one to do.** An adapter exists to terminate
arrival and express `block` in the local transport, and by the reasoning in
[§eBPF: an addition, never a requirement](#ebpf-an-addition-never-a-requirement) there is no
established mechanism for host-level eBPF alone to apply a `Disposition` — no analogue of Envoy's local
`403` for a bare eBPF program. Since
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) the proxy does not even
load eBPF; it *consumes* signal others produce. A path we only consume is not a position we stand in,
and a position we do not stand in needs no adapter.

**This is consistent with, not a revision of, the six-flavor count.** eBPF stays a row in
[ADR 0007](decisions/0007-deployment-flavors.md)'s table — ADR 0016 declined to promote or demote it,
and ADR 0021's adapter vocabulary post-dates both without contradicting either. The count of *flavors*
is six; the count of *adapters* is five; the two numbers differ for one stated reason. Read "one core,
three adapters" as shorthand for the named three, exactly as ADR 0021 wrote it.

## Operating models: white-box and black-box

Adoption does not require owning the MAS. Two models, distinguished by whether the application is
instrumented:

| | **White-box** | **Black-box** |
|---|---|---|
| MAS application is | owned and instrumented | neither owned nor instrumented |
| Trace path to CF ingestion | the application emits directly, via an **OpenTelemetry-based SDK**, mapped onto `ioc.cf.tracing.v1` (`-4hf`) | **the proxy propagates traces**, through the **Envoy filter and Wasm injector**, emitting `TraceItem` natively. eBPF signal may enrich this where the cluster already produces it, but the proxy never loads a program ([ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)) |
| Semantic richness | high — tool names, arguments, intent are visible in-process | boundary-level, enriched by CF trajectory reconstruction |
| Integration effort | code change in every agent | a deployment change; no application change |
| Fits | first-party agents, product teams, dev and test | gray-box and cross-vendor MAS — IoC's stated target |

The black-box model is the adoption argument, and it is the case the architecture diagram depicts.
It is what lets an organization enforce on a MAS it did not write, and it is why trace propagation
is the proxy's responsibility and not a precondition on the workload. See
[ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md).

**The December prototype cannot show the difference between these two rows.** They differ by exactly
one thing — who produces the trace — and since
[ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) tracing is
unscheduled. What December demonstrates is the *Integration effort* row: black-box **mediation** from
a deployment change, with the workload unmodified, which is the claim adoption actually rests on. What
it cannot demonstrate is any part of the *Trace path to CF ingestion* row. A demo that shows mediation
on an uninstrumented MAS and lets an audience infer the observability story is exactly the conflation
ADR 0024 exists to prevent.

## Deployment environments: constraints and degradation modes

The previous two sections named six deployment flavors (ADR 0007) and two operating models
(ADR 0008). This section works through what each flavor actually looks like on the ground: its
topology, its constraints, how white-box and black-box behave *within* it specifically, which
`Disposition`s it can enforce, how it degrades when a precondition is missing, and how strong its
non-bypassability claim is. It groups the six ADR-0007 flavors into **five** headings, because eBPF
is not treated here as a standalone sixth path — see the callout immediately below.

**Convention used below.** **No flavor is implemented** — what exists is a client and audit
foundation with no mediation of live traffic and no mediation adapter of any kind (see
[Progress against architecture](#progress-against-architecture)) — so "today" cannot mean "running in
production." Here, **today** means what the architecture of record — the ADRs and specs — currently
specifies as the mechanism; **target** means specified but contingent on an unresolved spike,
disagreement, or undecided design choice. Neither word implies the mechanism is built.

### eBPF: an addition, never a requirement

Wherever eBPF appears below, it is **consumed, never loaded**. The proxy opportunistically reads
eBPF-derived signal that already exists on the host or cluster — from Cilium, or from another agent —
and uses it to enrich process discovery and correlation. It does **not** ship eBPF probes of its own:
no privileged DaemonSet, no `CAP_BPF` request, no kernel-version support matrix.

That was an open question until 2026-08-28. This document had posed it — own and ship a privileged
loader, versus stay a strictly passive consumer — and said it was pending in Beads when no bead
existed; `-15c.2` was filed during the ADR 0016 consistency audit and answered by
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md): **passive consumer.**
The privilege a loader would need is the hardest thing to get approved into a deployment, and by this
document's own reading (below) a loader buys correlation depth on the December flavor, never
enforcement power.

**That decision took the eBPF trace path out of December.**
[ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) had named
host-level eBPF *propagation* of `traceparent` a December deliverable (`15c.1`) — and propagation
means writing trace context into traffic that does not carry it, which requires a loaded program.
There is no passive form of it. Rather than rescope `15c.1` into a deliverable contingent on cluster
tooling the project neither ships nor requires, 0018 removed the date: December's black-box
correlation is the Envoy filter and the Wasm injector, and passive eBPF consumption stays supported
and undated. `deployments/README.md` still lists a host eBPF propagator DaemonSet among its Helm
charts; that chart is not a December artifact and should not be built against a loader the project
has decided not to ship.

**eBPF is never a precondition for mediation to start or continue.** If eBPF is absent, the kernel is
too old, or no tooling on the cluster produces the signal, mediation works exactly as it would
otherwise. That invariant held before 0018 and is the reason 0018 costs so little.

On the Kubernetes sidecar flavor, the Envoy Go HTTP filter plus the Wasm `traceparent` injector
already satisfy the full mediation *and* black-box trace-propagation requirement on their own. This
is how this document reads ADR 0002's claim that eBPF and Envoy are collectively "load-bearing...
not optional" for black-box propagation: Envoy + Wasm alone already carry that requirement on this
flavor, so eBPF's marginal contribution there is additive — deeper process discovery, filling gaps
the HTTP-level filter alone might miss, autoinstrumenting agents whose framework the filter doesn't
capture well — never the thing carrying it.

The one flavor where an eBPF-based data plane is *load-bearing* rather than additive is
Kubernetes + Cilium, below — and even there it is Cilium's own per-node agent standing in for the
per-workload sidecar, not a general-purpose "eBPF flavor" that lets an adopter skip the sidecar
anywhere else. ADR 0007's literal table also lists a standalone "eBPF" row, targeted at "Kubernetes
clusters where sidecar injection is unwanted." This document does not carry that row forward as an
independent path: pure host-level eBPF interception has no established mechanism to apply a
`Disposition` — there is no analogue to Envoy's local `403` for a bare eBPF program — so "sidecar
injection unwanted, no Cilium in the cluster" is treated here as a degradation case under the
sidecar flavor, not as a sixth destination. This is this document's elaboration of ADR 0007's table,
not a revision of it — the ADR's own text is unchanged. Whether 0007 should be formally amended to
match was settled on 2026-08-14 by
[ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md): **it should
not.** 0016 declined to promote eBPF to a flavor, because promoting it would make the black-box trace
path look like a mediation position it is not. That reasoning survives
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) and is strengthened by
it: a path the proxy only *consumes* is plainly not a position it stands in. The six-flavor
enumeration and this five-heading grouping both stand.

### 1. AgentBridge — SLIM *(the default flavor)*

**The default flavor and December's lead deliverable**
([ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md)), and the only one not on HTTP.
Called the *SLIM mediation endpoint* until 2026-08-31
([ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)).

For MAS that communicate over SLIM rather than HTTP — L9 group episodes, A2A over SLIMRPC, MCP over
SLIM — the proxy registers as a first-class SLIM application under its own hierarchical name and
**terminates sessions on both sides** of a governed interaction. For point-to-point/SLIMRPC traffic
it holds a second session onward to the real peer and relays; for group channels it is a hub,
holding a session with each participating agent and moderating the governed channel it republishes
into.

This is the **declared** arrival mode, and the AgentBridge is the only adapter that uses it: the
peer's name resolves to the bridge, so it has an identity in SLIM's own namespace. The other two
adapters are transparent — the agent addresses the real peer and is redirected in. MLS leaves no
payload-visible network position to interpose from, so a declared endpoint is not a preference here,
it is the only workable position ([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)).

**That premise is now verified rather than cited.** [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md)
checked it against SLIM's shipped source: one application holds many sessions, an endpoint holds its
own session's MLS keys and reads its plaintext, a moderator does read plaintext (so the group hub
works), and a plain group member cannot veto delivery (so joining one is not enough). AGNTCY ships the
same terminate-and-relay move itself in `slim-mcp-proxy`. Two consequences for how this section should
be read: **the containment layer below is genuinely optional**, not merely declared so — nothing in
the mediation path needs it — and *"payload-blind at every network position"* holds **when MLS is
enabled**, which is a per-session option (`Option<MlsSettings>`). Where a MAS runs without MLS the
AgentBridge behaves identically, because it mediates by being an endpoint either way.

**Two modes, and everything else in this section describes the first.** Since
[ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md) the AgentBridge has a **relay**
mode — terminate a session on each side and republish, the default and December's bar — and a
**Hosted AgentBridge** mode, which runs the mediation core in-process inside AGNTCY's `agentbridge`
at the `RequestHandler` / `AgentExecutor` seam, above MLS, where the plaintext already is. The hosted
mode's arrival is neither declared nor transparent but **hosted**: nothing is redirected and no name
resolves to us. It buys away the MLS termination trade entirely and pays for it in
non-bypassability — it is cooperative, so an agent not running SHADI's `agentbridge` was never in
path. It is a target **after December**, gated on AGNTCY publishing a seam it does not publish today
(`P11`, `-02j.8`), and containment is a **precondition** of it rather than an option. **The
default-flavor claim in [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) refers to
the relay mode**, and the two must not be presented as interchangeable. Details in
[`specs/slim-mediation.md`](specs/slim-mediation.md#mediation-modes).

```mermaid
flowchart TB
  %% --- Same palette as "The picture": slate for our band, teal-grey for CF, muted grey for optional ---
  %% NOTE on subgraph titles: keep them to two or three words. A longer one is visually clipped,
  %% and a classDef name used as a word in a title (e.g. "optional") truncates it at that token.
  %% Anything load-bearing belongs in a node label, which renders reliably.
  classDef pod fill:#eef2f6,stroke:#51637a,stroke-width:1px,color:#1f2933
  classDef adapter fill:#e4ecf5,stroke:#3f6096,stroke-width:2px,color:#22304a
  classDef core fill:#eef2f6,stroke:#51637a,stroke-width:1px,color:#1f2933
  classDef cf fill:#e9f0ee,stroke:#4a6b60,stroke-width:1px,color:#1f2933
  classDef optional fill:#f4f5f6,stroke:#9aa5b1,stroke-width:1px,color:#6b7280,stroke-dasharray:4 3
  classDef outside fill:#ffffff,stroke:#9aa5b1,stroke-width:1px,color:#6b7280,stroke-dasharray:4 3

  subgraph SANDBOX["Containment layer"]
    direction LR
    agent["Agent workload<br/><i>unchanged — black-box</i>"]:::pod
    gate["<b>SOCKS5 exit gate</b> — OFF BY DEFAULT<br/><i>the only way out: the kernel confines all<br/>outbound TCP to this one loopback port</i><br/>Landlock / Seatbelt<br/>DNS-name allow-list, pre-resolution"]:::optional
    agent -->|"all outbound TCP"| gate
  end

  subgraph EP["Enforcement Proxy"]
    direction LR
    bridge["<b>AgentBridge</b><br/><i>declared — the peer's name resolves here</i><br/>terminates session 1, opens session 2 onward"]:::adapter
    core["<b>Mediation core</b> — <i>shared by every flavor</i><br/>buffer → submit → apply → record → emit"]:::core
    bridge ==> core
  end

  peer["Real peer agent<br/><i>or MCP server</i>"]:::pod
  llm["External model provider<br/><i>third party</i>"]:::outside

  subgraph CF["Cognition Fabric · peer T3"]
    direction LR
    enf["<b>Enforcing CF APIs</b><br/>ioc.cf.enforcement.v1"]:::cf
    ing["<b>CF ingestion</b><br/>ioc.cf.tracing.v1"]:::cf
  end

  style SANDBOX fill:#fafbfc,stroke:#9aa5b1,color:#6b7280
  style EP fill:#f5f7fa,stroke:#51637a,color:#1f2933
  style CF fill:#f2f6f4,stroke:#4a6b60,color:#1f2933

  %% MEDIATED leg — A2A / MCP over SLIM
  agent ==>|"<b>MEDIATED</b><br/>A2A / MCP over SLIM<br/>MLS-encrypted · session 1"| bridge
  core ==>|"session 2 · relayed<br/><i>block = bus-native non-delivery,<br/>with an explicit signal — never silent</i>"| peer

  %% CONTAINED leg — agent to LLM over HTTPS
  gate -.->|"<b>CONTAINED, NOT MEDIATED</b><br/>HTTPS · never enters a SLIM session<br/><i>no submit · no Disposition · no audit record</i><br/>ADR 0019 + 0022"| llm

  %% The two outbound contracts
  core ==>|"<b>①</b> SUBMIT ▶ <i>by reference, blocking</i>"| enf
  enf -.->|"<b>①</b> ◀ DISPOSITION · <i>allow · block</i>"| core
  core ==>|"<b>②</b> EMIT ▶ <i>emit-only</i>"| ing
  ing -.->|"<b>②</b> ◀ IngestAck"| core
```

**Read the two legs out of the agent, because they are the whole point.** The SLIM leg is
**mediated**: it reaches the AgentBridge because the peer's name resolves there, and every item on it
is submitted to CF and gets a `Disposition`. The HTTPS leg to a model provider is **contained, not
mediated**: it never enters a SLIM session, so the AgentBridge cannot see it. Where the optional
containment layer is deployed, that leg can reach the providers an operator allow-listed and nothing
else — but it still produces no `Disposition` and no audit record, and it is **not counted as
enforced** ([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md),
[ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). Everything below
the adapter — the whole core, both contracts, the evidence record — is the same implementation the
other five flavors use.

**Constraints**

| Requirement | Detail |
|---|---|
| Transport prerequisite | MAS components use SLIM (data plane + session layer + control plane); `slim-a2a-python` and `slim-mcp-python` are the production reference transports named in ADR 0010 |
| Privilege | No host/network privilege — mediation happens by being an authenticated SLIM application, not by capturing packets |
| Adopter controls | Operator-run SLIM control plane (channel manager + controller) must steer/admit the proxy's hierarchical name into the governed sessions/channels; no agent code change is required of the agents themselves |
| Confidentiality trade | Terminating MLS at the enforcement domain means governed traffic is end-to-end encrypted between each agent and the enforcement domain, not between the agents themselves — pending security review (`ioc-scaling-enforcement-proxy-02j.4`). **Relay mode only** — the hosted mode does not terminate MLS ([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)). Two inputs from [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) narrow the review without settling it: AGNTCY's own Channel Manager is plaintext-capable by default on every MLS channel it moderates, so this is structurally similar to what SLIM already ships rather than a novel downgrade; and MLS is optional per session, so some MAS are not paying the trade at all |
| **Coverage boundary** | **SLIM traffic only.** An agent's HTTPS call to an external model provider never enters a SLIM session and is **not mediated** — no `Disposition`, no audit record, and not counted as enforced ([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)). No composed HTTP position is supported alongside this flavor |
| **Containment layer** | **Optional, off by default** ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). Where deployed, the kernel confines the agent's outbound TCP to a single SOCKS5 exit gate that allow-lists by DNS name pre-resolution, so the uncovered egress above becomes **constrained** rather than open. It never terminates TLS, so it changes containment and **not** the coverage boundary. Linux (Landlock) and macOS (Seatbelt) only; TCP only; bypassable on Windows. First implementation: AGNTCY SHADI's `shadi_sandbox`. **Verified genuinely optional for the relay mode** ([ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md)) and **required for the hosted mode**, by SHADI's own constraint ([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)) |
| **Runtime** | **Native Rust**, built against `agntcy/slim`'s crates directly rather than through the UniFFI bindings ([ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md), 2026-09-07, closing `-02j.3`). *Read "Open — which runtime hosts the mediator — Go/UniFFI, native Rust, or Python" here until then.* The Go bindings do exist and expose the whole surface the relay needs, so this was a cost comparison rather than a capability question; what decided it is that the *"forks the mediation core"* argument against Rust assumed a Go supervisor no ADR ever took ([ADR 0028](decisions/0028-rust-is-the-data-plane-language.md)), and that the Go path's costs — cgo, a ~150 MB per-platform static library fetched from GitHub Releases, async-as-blocking, manual `Destroy()` — are operational and permanent. Both inputs the earlier row named now point the same way: SHADI's sandbox is a Rust library, so containment is hosted in-process, and the hosted mode could link the core directly |
| Open | Whether AGNTCY publishes the `agentbridge` mediation seam at all (`P11`, `-02j.8`), and which of the two steering forms a deployment uses — controller-side, or the caller's destination value repointed (`-8gt`) |

**White-box vs. black-box here**

- *White-box:* the app emits its own spans; the AgentBridge still mediates and still carries
  `traceparent` in SLIM message metadata (plus the L9 episode URN) for any hop not separately
  instrumented.
- *Black-box:* the AgentBridge is both the mediation point and the trace-propagation point. There
  is no separate eBPF/Envoy propagation path here — SLIM is not HTTP, and MLS makes network-level
  propagation moot; propagation instead rides in SLIM message metadata. Semantic richness is
  boundary-level, though the L9 episode URN gives group-episode correlation a richer key than a bare
  trace ID.

**Dispositions**

- *Initial delivery:* `allow` and `block`. All four have transport-native forms specified in
  `specs/slim-mediation.md` — `allow`/`modify` republish (unchanged/amended); `block` is a structured
  SLIMRPC denial, a publish-suppression plus fabric-origin denial control message, or an L9
  `commit`/`abort`, depending on shape; `inject` publishes fabric-marked additional messages — but
  `modify` and `inject` are deferred
  ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)). A payload that is
  neither L9 nor a recognized tool-call protocol is mediated at metadata level only.
- *Target:* unchanged for L9/MCP/A2A-over-SLIMRPC payloads — the open items (runtime, MLS trade) are
  implementation and policy questions, not gaps in which `Disposition`s are reachable.

**Degradation modes**

| Trigger | Effect | Status |
|---|---|---|
| Payload is neither L9 nor a recognized tool-call protocol | Mediated at metadata level only (source, destination, channel, size, timing); recorded and traced, may be blocked — but `modify`/`inject` do not apply, and the proxy must say so explicitly rather than silently narrow the disposition. | Decided (`specs/slim-mediation.md`) |
| Agent reaches a different SLIM instance, or a channel the operator did not bring under governance | Unenforced and produces no record — the same "traffic that never reaches the proxy is unenforced" boundary as every other flavor, restated for SLIM's admission model. | Decided boundary |
| **Agent calls an external LLM over HTTPS** | Unenforced and produces no record. The call never enters a SLIM session, so the AgentBridge cannot see it; this is a **stated coverage boundary**, not a failure of the flavor, and the demo narrative and mediation-coverage KPI must exclude it. **With the containment layer deployed** the call is still unenforced and still produces no record, but it can only reach allow-listed destinations — contained, not mediated. | Decided boundary ([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md), [ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)) |
| Containment layer absent, or present on Windows, or the traffic is UDP | Egress is unconstrained as well as unmediated — the pre-0022 behavior. The flavor still meets its December bar, because containment is optional and no claim rests on it. | Decided boundary ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)) |
| Security review on MLS termination concludes the confidentiality trade is unacceptable as designed | This flavor's terminate-and-relay design would need revisiting; the rejected alternatives (join-as-observer, disable MLS, data-plane hook) are each explicitly weaker per ADR 0010. | Open — pending security review (`ioc-scaling-enforcement-proxy-02j.4`) |
| ~~Runtime-hosting choice unresolved~~ | Not reachable — the runtime is **native Rust** since [ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md), so there is no unresolved choice to degrade from. Kept as a struck-through row because it was a live degradation mode until 2026-09-07. The row's own point held throughout: the choice never affected `Disposition` semantics, only implementation cost and fidelity. | Retired by [ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md) |
| **SLIM's controller does not restrict who may subscribe to a name** | The non-bypassability rating below is a target rather than an established property: another workload could claim a governed name. Mediation itself is unaffected — it needs only endpoint membership. Cuts both ways, since unrestricted subscription is also how the proxy is steered into path. | **Open, and newly known** ([ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md), `-t5u`) |
| AGNTCY does not publish the `agentbridge` mediation seam | The **hosted** mode is unavailable; the relay mode is unaffected and is what December ships. Costs a mode, not a flavor. | Open, off the critical path (`P11`, `-02j.8`) |

**Non-bypassability:** Strong **in design, contingent in fact** — and since 2026-09-02 the second
half has to be said with the first. Admission to a governed channel requires an invitation from the
channel manager and a route from the controller, both operator-run, so bypass is an admission
decision rather than a network question — unlike the HTTP flavors, where bypass is explicitly left
open (`ioc-scaling-enforcement-proxy-4fo`). What
[ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) could not confirm is the
mechanism the second half of that needs: `agntcy/slim` issue #1554 describes the current state as
*"any service connected to a SLIM node can subscribe to any name without restriction"*, and the
controller-pushed subscription policy that would fix it is closed as completed but was not locatable
in the source. So **do not write "non-bypassable" about this flavor without the contingency**, and do
not count admission control as an established control in the mediation-coverage KPI or the demo
narrative until AGNTCY confirms where the ACL shipped (`-t5u`, a named question on `-8gt`). An agent
reaching a *different* SLIM instance or an ungoverned channel is still unenforced and produces no
record — a scope boundary rather than a weaker claim, and the one case the optional containment layer
narrows, since a confined agent cannot reach an unlisted SLIM node either. In the **hosted** mode this
rating does not apply at all: that mode is cooperative, so non-bypassability is *none by design*
([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)).

### 2. Kubernetes — sidecar + Envoy filter, enriched by eBPF signal where the cluster produces it

**The flavor for the primary production substrate**, and the lowest-cost adoption path of any flavor —
deployment-only, no image change and no code change. It was also *the default flavor* until
2026-08-31, when [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) moved
defaulthood to the AgentBridge; Kubernetes' standing as the primary production substrate is
unchanged, and that was always the separable half of ADR 0007's claim.

A per-workload sidecar is injected into the agent's pod, running an Envoy Go HTTP filter — the
**Envoy filter adapter** — that buffers each in-scope HTTP call, submits it to the Enforcing CF APIs,
and applies the returned `Disposition`; a Rust `proxy-wasm` plugin injects a missing `traceparent` at
the AUTHN phase. Where the cluster already runs eBPF tooling of its own, the proxy may **consume**
what it produces for deeper process discovery — but it deploys no probes and loads no programs of its
own ([ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)).

This is the **transparent** arrival mode: the agent addresses the real peer and is redirected in, so
the proxy appears nowhere in the workload's configuration. That is the property the charter states as
mediation from a deployment change alone, and it is why the AgentBridge's declared mode is not
generalized to this flavor
([ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)).

```mermaid
flowchart LR
  classDef pod fill:#eef2f6,stroke:#51637a,stroke-width:1px,color:#1f2933
  classDef adapter fill:#e4ecf5,stroke:#3f6096,stroke-width:2px,color:#22304a
  classDef core fill:#eef2f6,stroke:#51637a,stroke-width:1px,color:#1f2933
  classDef cf fill:#e9f0ee,stroke:#4a6b60,stroke-width:1px,color:#1f2933
  classDef optional fill:#f4f5f6,stroke:#9aa5b1,stroke-width:1px,color:#6b7280,stroke-dasharray:4 3
  classDef outside fill:#ffffff,stroke:#9aa5b1,stroke-width:1px,color:#6b7280,stroke-dasharray:4 3

  subgraph POD["Agent pod — sidecar injected by the operator"]
    direction TB
    agent["Agent workload<br/><i>config untouched — it addresses the real peer</i>"]:::pod
    envoy["<b>Envoy filter adapter</b><br/><i>transparent · redirected in by iptables / mesh</i><br/>buffers the in-scope HTTP call"]:::adapter
    wasm["Wasm traceparent injector<br/><i>Rust proxy-wasm · black-box only</i>"]:::optional
    core["<b>Mediation core</b> — the same one the AgentBridge uses<br/>buffer → submit → apply → record → emit"]:::core
    agent ==>|"<b>REDIRECTED IN</b><br/>client→agent · A2A · A2MCP · A2LLM<br/>the 5 in-scope HTTP paths"| envoy
    envoy ==> core
    envoy -.- wasm
  end

  peer["Real upstream<br/><i>peer agent · MCP server · model provider</i>"]:::outside

  subgraph CF["Cognition Fabric (CF) — peer T3"]
    direction TB
    enf["<b>Enforcing CF APIs</b><br/>ioc.cf.enforcement.v1"]:::cf
    ing["<b>CF ingestion</b><br/>ioc.cf.tracing.v1"]:::cf
  end

  style POD fill:#f5f7fa,stroke:#51637a,color:#1f2933
  style CF fill:#f2f6f4,stroke:#4a6b60,color:#1f2933

  core ==>|"forwarded upstream on <i>allow</i><br/><i>block = Envoy local 403 —<br/>the upstream is never called</i>"| peer
  core ==>|"<b>①</b> SUBMIT ▶ <i>by reference, blocking</i>"| enf
  enf -.->|"<b>①</b> ◀ DISPOSITION · <i>allow · block</i>"| core
  core ==>|"<b>②</b> EMIT ▶ <i>emit-only</i>"| ing
  ing -.->|"<b>②</b> ◀ IngestAck"| core
```

Compare this with the AgentBridge diagram above and the point of
[ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) is visible: only
the top band differs. The arrival mode changes from declared to transparent and `block` changes from
bus-native non-delivery to a local 403 — and the mediation core, both contracts, and the evidence
record are the same implementation.

**Constraints**

| Requirement | Detail |
|---|---|
| Cluster prerequisite | Kubernetes, with an operator/webhook able to inject the sidecar and configure `EnvoyFilter` / `WasmPlugin` resources |
| Privilege | Sidecar and Wasm injector run as ordinary workload-level containers — no elevated host privilege required for this path itself |
| Adopter controls | Deployment/manifests only — no agent code or image change; the workload can remain entirely unmodified (transparent interception) |
| eBPF enrichment — privilege | **None.** Since [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) the proxy loads no eBPF programs, so it asks for no host or kernel privilege and commits to no kernel version. Whatever tooling produces the signal carries its own privilege, and that is the cluster operator's existing decision, not a new ask from us |
| eBPF enrichment — prerequisite | Tooling already present on the cluster that produces the signal; **not required** for this flavor to mediate or to propagate traces |

**White-box vs. black-box here**

- *White-box:* the agent emits its own OTel-based spans directly to CF ingestion; the sidecar still
  mediates and applies the `Disposition`, and the Envoy filter / Wasm injector still carry
  `traceparent` for any hop the app doesn't instrument itself.
- *Black-box:* the Envoy filter and Wasm injector *are* the black-box trace-propagation path on this
  flavor — full stop. eBPF, if deployed, is additive only. Semantic richness is boundary-level,
  enriched by CF trajectory reconstruction (how much this closes the gap to white-box is open —
  `ioc-scaling-enforcement-proxy-7zk`).

**Dispositions**

- *Initial delivery:* `allow` and `block` (Envoy local `403`) — the deferral in
  [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md) applies to every flavor,
  and `enforcement-rules.md` marks the `modify` / `inject` rows as target-state with nothing on the
  wire behind them.
- *Target:* unchanged — no disposition-specific open question narrows this set for this flavor. (The
  submit is now specified as reference-only and blocking
  ([ADR 0011](decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)), but
  the `Disposition` message shape is still open project-wide: `modify` carries no content to apply
  and `inject` is absent from the agreed response surface —
  `ioc-scaling-enforcement-proxy-2my.5`. That is a cross-flavor gap, not one specific to the
  sidecar.)

**Degradation modes**

| Trigger | Effect | Status |
|---|---|---|
| No eBPF signal available — the cluster runs no such tooling, or it produces nothing the proxy can read | Proxy still mediates and applies the full target `Disposition` set via the Envoy filter — `allow` and `block` in the initial delivery, `modify` and `inject` when their deferral is lifted ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)) — and still propagates `traceparent` via Envoy + Wasm. Only the process-discovery enrichment is lost — not enforcement power, not black-box trace propagation. **This is now the expected case rather than a degradation**, since the proxy no longer ships anything that would produce the signal ([ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)). | Decided |
| Sidecar injection blocked (cluster policy refuses injection) and the cluster has no Cilium | The proxy cannot get in path for this workload via this flavor at all. The workload is unmediated; if it happens to be instrumented it may still feed the Analytics tier on its own, but the Enforcing tier's guarantees do not apply — this is a concrete instance of the charter's stated non-goal that "a workload that can bypass the proxy is not enforced." | No confirmed enforcement fallback |
| Sidecar injection blocked but the cluster runs Cilium | See **Kubernetes + Cilium** (§4) below — Cilium *may* stand in for the per-workload sidecar | Open — gated on `ioc-scaling-enforcement-proxy-gxf` / `edg.1` |
| Kernel too old, or the cluster's eBPF tooling lacks privilege | Same effect as the first row — enrichment is lost, nothing else. The proxy is not the party asking for that privilege | Decided |

**Non-bypassability:** Depends on how traffic reaches the sidecar — delegated vs. transparent, a
dimension independent of the flavor (`specs/traffic-paths.md`). Transparent interception is required
for black-box MAS and is the strong case; a delegated path is bypassable by a caller that ignores
the routing configuration. Whether a given workload can dodge sidecar injection entirely is the
charter's open non-bypassability question (`ioc-scaling-enforcement-proxy-4fo`) — this flavor does
not resolve it.

### 3. Container Runtime + Supervisor adapter (non-Kubernetes)

For containerized MAS that do not run on Kubernetes — docker-compose on a single host, edge,
air-gapped, or a design-partner evaluation environment — a supervisor process runs as **PID 1**
inside the agent's container. It spawns the original container command as its child, owns that
child process, and mediates its traffic through the **supervisor adapter** — the same mediation core
as every other flavor, packaged as a container entrypoint rather than as a sidecar, and without
Envoy. **That data plane is written in Rust** — the same language as the mediation core and the
other two adapters ([ADR 0028](decisions/0028-rust-is-the-data-plane-language.md), 2026-09-07), which
matches the supervisor's own observation prototype. *Read "Which runtime that data plane is written
in is not decided … the choice is open on `-02j.3`" here until 2026-09-07, and "a standalone **Go**
proxy data plane" until 2026-08-31 — the first overstated an open question, the second asserted a
language decision that had never been taken.* What is **still** open is the supervisor's `block`
form, which this document and the glossary describe as a refused listener while the text above
describes a 403-analogue via a standalone proxy: two incompatible mechanisms, neither specified
(`ioc-scaling-enforcement-proxy-x8v`). Settling the language removed a variable from that question
rather than answering it.

**Interception is transparent, and transparent only** — a redirect inside the container's own
network namespace, matching the project's black-box non-bypassability posture. The **delegated**
mode (environment-variable proxy configuration) **does not ship**: it is silently bypassable by a
client library that ignores proxy configuration, producing no error, no record, and no signal that
mediation was skipped. Settled 2026-08-28 by
[ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md), closing
`ioc-scaling-enforcement-proxy-df5.1`.

The consequence is a **hard precondition, not a fallback**: the supervisor requires the added
capability at container start, and where a host refuses it the flavor is **unavailable**. That cost
falls precisely where the flavor was aimed — compose hosts, edge and air-gapped boxes,
design-partner environments are the least likely to grant it — and it is accepted deliberately, in
exchange for an honest answer at deployment time instead of a silent enforcement gap at runtime.

**Constraints**

| Requirement | Detail |
|---|---|
| Runtime prerequisite | Any container runtime capable of running Docker/OCI containers without Kubernetes (compose, single host, edge, air-gapped) |
| Privilege | An added capability at container start, to redirect the child's traffic inside its own network namespace. **Required, with no weaker mode to fall back to** ([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md)) — the flavor is unavailable on hosts that refuse it |
| Adopter controls | An **image change**, not a code change — the agent's image entrypoint becomes the supervisor, original command as its child; the adopter must be able to rebuild or rebase the image |
| Language | None — one binary regardless of the agent's language |

**White-box vs. black-box here**

- *White-box:* the app emits its own spans; the supervisor still mediates and still
  creates/forwards `traceparent` at the container boundary for any hop the app doesn't instrument.
- *Black-box:* the supervisor is both the mediation point and the trace-propagation point — the same
  dual role Envoy plays in the **sidecar + Envoy** flavor (§2). Semantic richness is
  boundary-level, same posture as that flavor.

**Dispositions**

- *Initial delivery:* `allow` and `block`, with a transport-native `block` form via the standalone
  proxy analogous to Envoy's local `403`. All four are this flavor's job in the target
  (ADR 0007, `enforcement-rules.md`); `modify` and `inject` are deferred
  ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)).
- *Target:* unchanged — the open question here is *interception mode*, not which `Disposition`s are
  reachable.

**Degradation modes**

| Trigger | Effect | Status |
|---|---|---|
| Host refuses the added capability at container start | **The flavor is unavailable** — reported as unavailability, not degraded to a weaker interception mode. There is no delegated fallback to fall back to. | Decided ([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md)) |
| ~~Supervisor running in **delegated** mode (proxy env vars for the child)~~ | Not reachable — the delegated mode does not ship, so this is no longer a degradation mode. Kept as a struck-through row because it was a live option until 2026-08-28. | Retired by [ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md) |
| Adopter cannot rebuild or rebase the agent image (opaque running container) | This flavor cannot mediate the workload at all. | Decided (ADR 0007 states this limitation plainly) |

**Non-bypassability: strong, and now unconditionally so.** Owning PID 1 means owning the child's
environment, lifetime, and network namespace — "the strongest non-bypass position short of a cluster
data plane," as this document puts it above. That claim used to hold only of the mode the project had
not yet committed to; since [ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md)
it holds of the flavor as shipped, with no caveat about the child's client library. The residual risk
moved from *runtime bypass* to *deployment availability*: the flavor either has its capability and
enforces, or it does not run.

### 4. Kubernetes + Cilium

Clusters already standardized on Cilium run its eBPF-based data plane as a per-node agent —
effectively a sidecar at the node level, already deployed as a DaemonSet in every Cilium cluster.
The **target** design — **not yet confirmed** — is for that per-node agent to be the interception
*and* mediation point instead of a per-workload sidecar. Whether that target is reachable is exactly
what disagreement `ioc-scaling-enforcement-proxy-gxf` and spike `ioc-scaling-enforcement-proxy-edg.1`
exist to answer: Position A says Cilium can mediate; Position B says its strength is L3/L4 and flow
visibility, and L7 L9-message mediation belongs to Envoy.

**Constraints**

| Requirement | Detail |
|---|---|
| Cluster prerequisite | Kubernetes with Cilium as the CNI/data plane |
| Privilege | Cilium's agent already runs privileged and host-level as a DaemonSet — Cilium's own existing prerequisite, not something this flavor adds |
| Adopter controls | Deployment-only *if* the target is confirmed — no per-workload sidecar, no agent code or image change |
| Kernel prerequisite | Whatever Cilium itself already requires for its eBPF data plane; not separately specified in the architecture of record |

**White-box vs. black-box here**

- *White-box:* identical posture to the **sidecar + Envoy** flavor (§2) — the app emits its own spans; whichever mechanism
  ends up mediating still applies the `Disposition` on any hop the app doesn't instrument.
- *Black-box, TARGET (not yet confirmed, Position A):* Cilium's data plane both mediates
  (applies `allow`/`block`/`modify`/`inject`) and carries trace propagation, replacing the
  per-workload sidecar entirely.
- *Black-box, FALLBACK (if the spike concludes Position B — observe-only):* Cilium carries
  flow-visibility / trace-propagation only, into CF ingestion; it does not mediate. A per-workload
  sidecar (the **sidecar + Envoy** flavor, §2) is still required on the same cluster for actual
  enforcement, and Cilium
  becomes a trace/flow-visibility enhancement layered *under* the sidecar flavor rather than a
  replacement for it.

As general context on how Cilium implements L7 policy today — independent of what this project's
spike concludes — its enforcement mechanism runs through an embedded per-node Envoy instance inside
the Cilium agent, with eBPF handling L3/L4 steering of matched traffic to that embedded Envoy rather
than parsing L7 payloads directly. If the same pattern holds here, "Cilium mediates" would likely
mean, in practice, "Cilium's eBPF data plane steers in-scope traffic to a node-level embedded Envoy
instance running a variant of the same filter as the **sidecar + Envoy** flavor (§2)" —
structurally closer to a node-shared instance of that flavor's mechanism than to a wholly new
eBPF-native enforcement path. This is offered
to inform the spike, not as a settled conclusion.

**Dispositions**

- *Today:* none. Even the mechanism is unconfirmed — there is no specified way today for Cilium
  alone to apply any `Disposition`.
- *Target, Position A (if `gxf` resolves this way):* `allow`, `block`, `modify`, `inject` — the full
  set, as a property of the cluster data plane.
- *Fallback, Position B (if `gxf` resolves this way):* none via Cilium; enforcement continues to
  require the **sidecar + Envoy** flavor (§2) on the same cluster. Cilium then supplies trace
  propagation / flow visibility
  only.

**Degradation modes**

| Trigger | Effect | Status |
|---|---|---|
| Spike `edg.1` concludes Cilium can only observe (Position B) | Kubernetes+Cilium clusters must still run a per-workload sidecar for enforcement; Cilium is retained only as a trace/flow-visibility enhancement layered under the sidecar flavor. The "Cilium flavor" as an independent *enforcement* path is retired in favor of this combined shape. | Open — the honest fallback this document surfaces, not yet decided |
| Spike `edg.1` confirms Cilium can mediate (Position A) | Kubernetes+Cilium clusters may drop the per-workload sidecar for mediation entirely; Cilium's per-node agent is the enforcement point. | Open — target, not yet confirmed |
| Cluster does not run Cilium at all | This flavor does not apply; use the **sidecar + Envoy** flavor (§2) | Decided (a precondition, not a degradation) |

**Non-bypassability:** *Target,* if Position A holds: strong — a property of the cluster data plane,
in principle comparable to the strongest HTTP-flavor position. *Today:* not established — no
confirmed mechanism means no confirmed non-bypassability claim either; treat this flavor as no
stronger than whatever the **sidecar + Envoy** flavor (§2) (or the fallback combined shape) already provides on the same
cluster.

### 5. In-process Interceptor SDK (dev/test only)

For development, testing, notebooks, and demos with no cluster, an in-process interceptor SDK is
imported into the agent process. It intercepts outbound calls, runs the same mediate → submit →
apply loop as every other flavor, and propagates `traceparent` in-process — replacing the sidecar,
Envoy filter, and eBPF entirely for this environment. Placed last, as the least production-relevant
flavor and the only purely cooperative one. eBPF autoinstrumentation does not apply here: the SDK is
cooperative and in-process by construction, so there is nothing at a host or kernel boundary for
eBPF to hook.

**Constraints**

| Requirement | Detail |
|---|---|
| Runtime prerequisite | None — no cluster, no container-runtime requirement |
| Privilege | None |
| Adopter controls | A **code change**: the agent process must import the SDK — the one flavor that is cooperative rather than deployment-only |
| Language cost | One implementation per language; Python first per ADR 0007, a second language is a deliberate investment decision |
| Scope | Development and testing only — not a gray-box/production mechanism, since it depends on the workload's cooperation |

**White-box vs. black-box here**

- *White-box:* natural fit — the same process can carry both the OTel-based instrumentation and the
  interceptor SDK's mediation loop, though the two must not be conflated (OTel SDK = observability
  instrumentation; interceptor SDK = mediation data path — ADR 0008).
- *Black-box:* does not apply in the gray-box/adversarial sense — the SDK is cooperative by
  construction, so an uninstrumented, unmodified third-party agent cannot be mediated this way at
  all. This is the flavor's fundamental limit by design, not a degradation.

**Dispositions**

- *Initial delivery:* `allow` and `block` — same contract, in-process, per ADR 0007; `modify` and
  `inject` deferred with every other flavor
  ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)).
- *Target:* unchanged; no open disposition-specific gap.

**Degradation modes**

| Trigger | Effect | Status |
|---|---|---|
| Agent process does not import the SDK | No mediation whatsoever for that process — not a partial degradation but the flavor's fundamental limit; this is why it cannot replace the Kubernetes flavors for the gray-box MAS that IoC targets (ADR 0007). | Decided, by design |
| A third-party/vendor agent in the mix that the adopter cannot modify | That agent is entirely unmediated by this flavor; only agents that imported the SDK are covered. | Decided, by design |
| SDK exists for one language but not the agent's | That agent cannot use this flavor until a port is built; per-language cost is a known recurring tax (ADR 0007). | Decided consequence, not yet resourced beyond Python |

**Non-bypassability:** None, by design — purely cooperative. This is the one flavor where "bypass"
is the wrong frame: an agent that never imports the SDK was never in path, rather than escaping a
position it started in. ADR 0007 positions this as the project's adoption accelerator for dev/test,
not a production non-bypass claim.

### Summary: flavor comparison

| Flavor | Substrate / Target | Mediation mechanism | Trace propagation mechanism | Dispositions in initial delivery¹ | Dispositions supported (target) | Non-bypassability strength | Key open question(s) | Adopter requirement |
|---|---|---|---|---|---|---|---|---|
| **AgentBridge** — SLIM *(default)* | MAS communicating over SLIM — L9 group episodes, A2A/MCP over SLIM. **Agent-to-LLM HTTPS is outside the boundary** (ADR 0019); optionally **contained** by the containment layer (ADR 0022) | The **AgentBridge** — a first-class SLIM application terminating sessions on both sides / moderating group channels. **Declared** arrival: the peer's name resolves to it. **Relay mode**, which is what every row here describes; a **hosted** mode running in-process inside AGNTCY's `agentbridge` is a target after December (ADR 0026) | `traceparent` in SLIM message metadata, plus the L9 episode URN | allow / block *(transport-native forms; modify / inject deferred — ADR 0013)* | allow / block / modify / inject (transport-native forms) | **Strong in design, contingent in fact** — admission is a SLIM control-plane decision rather than a network position, but the subscription ACL that claim needs could not be found shipped (ADR 0025, `t5u`). Non-SLIM egress is uncovered by design, not weakly covered — and **constrained** where the optional containment layer is deployed (ADR 0022). The hosted mode is cooperative: **none by design** | `t5u` (the subscription ACL, and with it this rating), `02j.4` (MLS termination, security review — narrowed by ADR 0025), `8gt` (the AGNTCY engagement, now gating the lead deliverable), `P11`/`02j.8` (the hosted mode's seam). **`02j.3` (runtime) closed 2026-09-07 — native Rust, ADR 0027** | Deployment/operator-config only from the workload's perspective; requires operator-run SLIM control plane |
| **Kubernetes — sidecar + Envoy filter** | Kubernetes — **the primary production substrate**; the default flavor until 2026-08-31 (ADR 0023) | The **Envoy filter adapter** — an injected per-workload Envoy Go HTTP filter. **Transparent** arrival: redirected in, config untouched; eBPF signal **consumed where the cluster produces it**, never loaded (ADR 0018) | Envoy filter + Wasm injector (`traceparent`) — the whole of it; eBPF enriches at most | allow / block *(modify / inject deferred — ADR 0013)* | allow / block / modify / inject | Strong if transparent interception + injection succeed; charter's non-bypassability question (`4fo`) is unresolved in general | `2my` (Disposition contract), `8pu` (shared mediation core), `4fo` (bypass) | Deployment-only (no code/image change) |
| **Container Runtime + Supervisor adapter** (non-Kubernetes) | Compose / single host / edge / air-gapped / design-partner trials | Supervisor as PID 1 in the agent's container, owns and mediates the child process through the **supervisor adapter**, without Envoy (the data plane is **Rust** — ADR 0028; `02j.3` closed 2026-09-07). **Transparent netns redirect only** — ADR 0017 | Supervisor creates/forwards `traceparent` at the container boundary | allow / block *(modify / inject deferred — ADR 0013)* | allow / block / modify / inject | **Strong, unconditionally** — the bypassable delegated mode does not ship; residual risk is availability, not bypass | Added capability at container start is a **hard precondition**; the flavor is unavailable where a host refuses it | **Image change** (rebuild/rebase), not a code change |
| **Kubernetes + Cilium** | Clusters standardized on Cilium | **Target (unconfirmed):** Cilium's per-node eBPF data plane as the interception/mediation point. **Fallback:** trace/flow-visibility only, sidecar still required | Cilium-native flow visibility into CF ingestion (settled regardless of mediate-vs-observe outcome) | none | allow / block / modify / inject **if** `gxf` resolves to Position A; otherwise none via Cilium (sidecar carries enforcement) | Target: strong (property of the cluster data plane); today: unestablished | `gxf` (mediate vs. observe-only), gated on spike `edg.1` | Deployment-only (cluster already runs Cilium) |
| **In-process Interceptor SDK** (dev/test only) | Development, testing, notebooks, demos — no cluster | In-process interception of outbound calls | In-process `traceparent` propagation | allow / block *(modify / inject deferred — ADR 0013)* | allow / block / modify / inject | **None, by design** — purely cooperative | `p6g` (SDK as product vs. tooling), per-language cost | **Code change** (cooperative import) |

¹ **Initial delivery** = the `Disposition`s the first build implements, per
[ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md) — `allow` and `block`, with
`modify` and `inject` deferred, not dropped. The **target** column is the architecture of record and is
unchanged by that deferral. Nothing in either column is implemented yet: no flavor mediates traffic
and no mediation adapter exists. See the convention note at the top of this section.

ADR 0007's literal deployment-flavor table lists a standalone sixth-of-six "eBPF" row on its own
("Kubernetes clusters where sidecar injection is unwanted"). It is not given a separate row above:
absent an established mechanism for host-level eBPF alone to apply a `Disposition`, that scenario is
treated here as a degradation case under the sidecar flavor (no Cilium in the cluster) or as the
Cilium flavor's target (Cilium in the cluster) — see the notes in each section above. This is this
document's elaboration of ADR 0007, not a revision of it.

See [ADR 0007](decisions/0007-deployment-flavors.md),
[ADR 0002](decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md),
[ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md),
[ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md),
[ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md),
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) and
[ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) for the
decisions this section elaborates; [`specs/traffic-paths.md`](specs/traffic-paths.md) and
[`specs/slim-mediation.md`](specs/slim-mediation.md) for the behavioral detail; and
[`discussions.md`](discussions.md) for `gxf` and `02j.4` as they evolve — `df5.1` and
`15c.2` closed on 2026-08-28 into ADRs 0017 and 0018, and `02j.3` closed on 2026-09-07 into
[ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md) and
[ADR 0028](decisions/0028-rust-is-the-data-plane-language.md).

## Evidence

One record per mediated item, carrying the **submitted form**, the **disposition**, the **applied
form**, and the **trace ID**. A `block` record proves the upstream was never called.

**In the December prototype this is the only evidence surface.** Since
[ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) nothing is
emitted to CF ingestion, so the audit record is the whole of what makes a demonstrated `block`
falsifiable rather than asserted — which raises `-06w.1` (AuditRecord v1) onto the critical path. The
record still carries `trace_id`, because that is a field of the **Enforcement** request and the join
key; `TraceItem` parity becomes forward-looking design, to be shaped now so it is non-breaking when
tracing is scheduled.

Evidence is not bookkeeping — it is the mechanism that makes the proxy's three hardest properties
falsifiable. Disposition fidelity, non-bypassability, and the correctness of `modify` and `inject`
are all claims that only the record can substantiate: a faulty amendment silently puts content into
an agent conversation that no participant said, and carrying both forms is what makes that
detectable after the fact.

Records are queryable per-pod through the sidecar admin API and cluster-wide through the operator
aggregator, and the **explorer UI** renders them alongside cross-hop traces. The record is the
*local* form of the same event the proxy emits as a `TraceItem`; the two share a trace ID and must
not disagree. See [`specs/request-log.md`](specs/request-log.md) and
[`../frontend/README.md`](../frontend/README.md).

## Where the tier ladder fits

The fabric exposes three API tiers to Cognition Engines — **Analytics** (read-only), **Active**
(can talk to the MAS, tool calling read-only), and **Enforcing** (can block, modify, inject).

Only **Enforcing** requires an in-path component, and that is the whole reason this project exists:
it is the only tier that can act on a MAS, and the only one that cannot be built without us. The
other two are fabric surfaces we neither serve nor build, though the traces we emit feed what
Analytics exposes. The full comparison lives with the contract it belongs to, in
[`specs/enforcement-contract.md`](specs/enforcement-contract.md).

## Alignment to the BHAG architecture

The proxy is the **Enforcement** block of the **Cognition Fabric for Scaling** area, under the
**IoC** BHAG, worked through the **Detective-Agent** use case. **GATS** — the IoC **Cognitive
Governance** area — is the consumer whose governance engines this component unblocks.

- **Shared Context** (the fabric's theme) — the fabric holds collective context and the Cognition
  Store; we neither maintain nor read our own copy.
- **Collective Innovation** (Cognitive Governance's theme) — CEs act as accelerators or guardrails;
  the proxy is the mechanism through which guardrail CEs *"enforce compliance, safety, and
  constraints."*
- **Shared Intent** (the L9 core's theme) — the L9 interaction is the unit we mediate.

We share the area with the **CF** T3 and the **OXP** T3. Our contracts are with **CF** — both the
Enforcement and Tracing contracts terminate there
([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)) — so OXP is an
area peer without a direct interface to us. The proxy is not downstream of either; it sits in the
MAS path and feeds the fabric.

## Progress against architecture

**Status: an initial client, audit foundation, and HTTP mediation core exist.** The current
implementation mediates explicitly configured HTTP paths through an Envoy Go filter, submits only
the four reference fields to CF, applies `allow` / `block`, and writes the local audit record. It
has been exercised against the local CF deployment; that is development validation, not a claim of
production readiness or complete coverage. This replaces the *"pre-implementation everywhere — no
source, build manifests, or deployment manifests"* status the page carried until 2026-08-31, which
stopped being true on 2026-08-28.

What runs today:

- A build system — a Go module under `backend/`, a `Makefile` (`build`, `test`, `proto-generate`,
  `enforcement-proxy-runtime-up`), buf-based proto codegen, and a Docker/Compose runtime under `deployments/`.
- `ioc-proxy-controller`, the audit schema owner: gRPC reads plus an internal append-only journal RPC,
  and a read-only HTTP gateway, backed by PostgreSQL.
- `pkg/cfenforcement` and `internal/core/enforcement` — reusable client and service modules against
  CF's published Enforcement API, covering the reference-only `allow`/`block` decision lookup.
- `ioc-sidecar-core` — a configured HTTP Envoy filter adapter that buffers bounded request bodies,
  keeps capture/redaction local, and sends final audit records to the controller over its internal
  gRPC journal RPC. Routes absent from the external sidecar spec bypass mediation. The Go fallback
  implements ADR 0029's bounded asynchronous writer: controller outages retry in the background and
  queue overflow or configuration teardown drops records with Envoy metrics. It remains superseded
  as the production data-plane direction by Rust.

What does **not** exist yet: L9, tool-call, A2A, SLIM and supervisor adapters; tracing emit; a
Kubernetes injection/controller path; application of `modify` or `inject`; and a Rust mediation
core or Rust Envoy host. [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md) supersedes
the Go Envoy path as the production direction; its Rust replacement is still an open integration
choice. The internal gRPC boundaries that exist are proxy-owned, **not** fabric contracts.

`frontend/`, `wasm/` and `sdk/` remain structure-only, each carrying a README describing
its intended role.

Live progress is not maintained in this architecture page. Generate roadmap state from Beads in
[`roadmap.md`](roadmap.md), summarize current health in [`status.md`](status.md), and track current
commitments in [`actions.md`](actions.md).

## Architectural decision records

Decisions are tracked as numbered ADRs in [`decisions/`](decisions/README.md). Pending decisions are
generated from Beads discussion rows in [`discussions.md`](discussions.md), and the combined index is
generated in [`decision-log.md`](decision-log.md). Do not duplicate ADR tables here.

## Technical risks and blockers

Risks and blockers are generated from Beads in [`issues.md`](issues.md). This architecture page only
names the enduring risk themes: the submit / `Disposition` contract, the `ioc.cf.tracing.v1`
ingestion contract, correctness of `modify` and `inject`, buffering and live-path latency,
non-bypassability in gray-box MAS, Cilium mediation scope, and — since [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) put the AgentBridge in the lead — the concentration of the project's only external dependency (AGNTCY, `P9`, `8gt`) onto the lead deliverable.

## Repository map

| Path | Role |
|---|---|
| `backend/` | The **control plane**, the `ioc-proxy-controller` audit BFF, and ownership of the audit schema — **Go**. Since [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md) the **mediation core and all three mediation adapters are Rust** and do not live here; the journal crosses that boundary as an RPC rather than a shared database driver ([ADR 0029](decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)). *This cell read "the shared enforcement core, the mediation adapters, and the control plane … where it lives is gated on `02j.3`" until 2026-09-07.* Where the Rust data path lives in the tree is an implementation question this table will answer once it exists |
| `backend/api/` | Proto/gRPC + REST contracts and generated stubs for **`ioc.proxy.v1`** — the proxy's own audit surface, plus a reserved unimplemented `EnforcementService` stub no binary registers. *Corrected 2026-09-04: this cell read "both `ioc.cf.enforcement.v1` and `ioc.cf.tracing.v1`" and it holds **neither**. `ioc.cf.enforcement.v1` is CF's file, consumed from CF's pinned `ioc-scale-cfn-svc` module rather than committed here; `ioc.cf.tracing.v1` exists only on unmerged `feat/cf-tracing-contract`.* |
| `backend/bpf/` | eBPF C for trace propagation and process discovery |
| `frontend/` | React explorer UI — evidence records and cross-hop traces |
| `wasm/` | Rust proxy-wasm `traceparent` injector |
| `sdk/` | The interceptor SDK data path, plus generated client stubs |
| `deployments/` | The **AgentBridge**'s deployment and SLIM control-plane configuration (the lead artifact since [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md)); Helm, Docker and minikube manifests; the Cilium flavor; container-supervisor base images and compose examples; optional containment-layer configuration |
| `scripts/` | Proto codegen and cluster helpers |

Each folder holds a README describing its intended contents. `backend/` and `deployments/` carry the
implemented client and audit foundation; `frontend/`, `wasm/` and `sdk/` are structure-only, while `scripts/` is **implemented** (docs/Beads automation and the buf codegen wrapper — the most non-Go code in the repo)
today (see [Progress against architecture](#progress-against-architecture)).
