# Architecture

<!-- kind: source · source of truth: GitHub (this file), derived from specs/architecture.pptx -->

> **The Cognition Fabric's only in-path node. Two outbound contracts, both to CF. The proxy
> applies — it does not judge.**

The Enforcement Proxy runs beside an agent workload, mediates the L9 conversations and tool calls
that workload takes part in, and applies the `Disposition` the Enforcing Cognition Fabric APIs
return. This page is the architecture of record; the "why" behind each choice lives in
[`decisions/`](decisions/README.md).

## The picture

```mermaid
flowchart LR
  subgraph MAS["MAS — Multi-Agent System · black-box · not owned"]
    direction TB
    user(["User / client"])
    agents["Agent cluster<br/>A2A mesh · L9 conversations"]
    tools(["Tools · MCP · LLM<br/>tool calling within / out of MAS"])
    user --- agents
    agents --- tools
  end

  subgraph POD["AI Agent Pod — proxy in path: transparent or delegated"]
    direction TB
    workload["Agent workload<br/><i>with SDK / unchanged</i>"]
    proxy["<b>Enforcement Proxy sidecar</b><br/>Envoy Go HTTP filter — buffers the L9 message,<br/>agent or tool call, applies the returned Disposition"]
    wasm["Wasm traceparent injector<br/>Rust proxy-wasm"]
    prop["eBPF / Envoy trace propagation"]
    workload --- proxy
    proxy --- wasm
    proxy --- prop
  end

  subgraph CF["IoC Cognition Fabric (CF) — peer T3: owns ingestion, trajectories, decisions"]
    direction TB
    enforcing["<b>Enforcing CF APIs</b><br/>Enforcement · ioc.ce.v1 · req/resp<br/>allow · block · modify · inject"]
    ingest["<b>CF ingestion</b> · ioc.cf.tracing.v1<br/>TraceItem stream → trajectory reconstruction"]
    ces["Cognition Engines<br/>out-of-process gRPC services<br/>Security Detections · Detective<br/>Investigations · CASA"]
    store[("Cognition Store")]
    enforcing --- ces
    ingest -->|trajectories| ces
    ces <-->|Publish / Retrieve-Notify| store
  end

  MAS ==>|<b>MEDIATE</b><br/>in-scope HTTP paths| POD
  proxy ==>|<b>submit</b> · SUBMIT → DISPOSITION| enforcing
  enforcing -.->|<b>apply</b>| proxy
  proxy ==>|<b>trace</b> · EMIT-ONLY| ingest
  ingest -.->|IngestAck| proxy
```

Three bands, read left to right. The **MAS** is the system being governed — and the depicted case is
the one IoC actually targets: black-box, not owned. The **AI Agent Pod** is where we live: the proxy
sits next to the agent workload, whether that workload adopted an SDK or is entirely unchanged.
**CF** is a peer T3 and everything to the right of us; it owns ingestion, trajectory reconstruction,
and — through the Cognition Engines — the decisions.

## Two outbound contracts

This is the load-bearing idea. The proxy has exactly **two** contracts, both outbound, both to CF:

| Contract | Wire form | Direction | Carries | Inbound value |
|---|---|---|---|---|
| **Enforcement** | `ioc.ce.v1` | request/response — on the live path | the mediated L9 message or tool call | the `Disposition` |
| **Tracing** | `ioc.cf.tracing.v1` | **emit-only** — off the live path | a correlated `TraceItem` per mediated interaction | an `IngestAck` |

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
[`specs/ce-grpc-contract.md`](specs/ce-grpc-contract.md), and
[`specs/tracing-contract.md`](specs/tracing-contract.md).

## The disposition loop

For every mediated L9 message or tool call:

1. **Mediate.** The proxy is in the path, and the Envoy Go HTTP filter **buffers** the item, so it
   is fully available before it takes effect. Buffering is what makes `modify` possible at all — and
   it is also where the latency budget is spent.
2. **Submit.** The proxy sends the item through the Enforcing Cognition Fabric APIs. It submits what
   it mediated; it does not enrich the item from fabric state.
3. **Disposition.** The tier returns a `Disposition`, one of:
   - **allow** — forward unchanged;
   - **block** — the upstream call or message delivery does not happen, and the caller gets a clear
     denial;
   - **modify** — the item is amended, and the amended form is what takes effect;
   - **inject** — one or more additional messages are added to the L9 interaction.
4. **Apply.** The proxy enacts the disposition. It does not second-guess it.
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

| Flavor | Mediation mechanism | Trace propagation | Target |
|---|---|---|---|
| **Sidecar + Envoy filter** *(default)* | Injected per-workload sidecar running an Envoy Go HTTP filter | Envoy filter preserves/creates/forwards `traceparent`; Wasm injector adds a missing one | Kubernetes — the primary production target |
| **eBPF** | Host-level interception and process discovery | eBPF propagates W3C trace context across workloads | Kubernetes, where sidecar injection is unwanted |
| **Cilium** | Cilium's eBPF data plane as the interception point | Cilium-native flow visibility into CF ingestion | Clusters standardized on Cilium |
| **Container supervisor** | A supervisor running as PID 1 inside the agent's container, spawning and owning the agent process and mediating its traffic | Supervisor creates/forwards `traceparent` at the container boundary | Containerized MAS **without** Kubernetes — compose, single host, edge |
| **Interceptor SDK** | In-process interception of outbound calls | In-process `traceparent` propagation | Development, testing, notebooks, demos |
| **SLIM mediation endpoint** | A first-class SLIM application that terminates sessions on both sides and relays, moderating the governed channels | `traceparent` in SLIM message metadata, plus the L9 episode URN | MAS communicating over SLIM — L9 group episodes, A2A over SLIMRPC, MCP over SLIM |

All six are architecture of record; they are not all December. **Sidecar + Envoy** and the **container
supervisor** are the two flavors in the December 2026 prototype, **Cilium** and the **SLIM mediation
endpoint** are dated January 2027, and the **interceptor SDK** is unscheduled — see
[`roadmap.md`](roadmap.md). What makes that sequencing safe is the shared mediation abstraction
(`ioc-scaling-enforcement-proxy-8pu`): the later flavors must reuse the core's submit-and-apply rather
than reimplement it, which means the abstraction has to be right by the supervisor, not by Cilium.

**Kubernetes is the primary target** because that is where production MAS deployments run. The
**Cilium flavor** is a first-class target, not a variant of the eBPF path — it trades a per-workload
sidecar for enforcement as a property of the cluster data plane. The **container supervisor** is the
no-Kubernetes production path: it costs an **image change rather than a code change**, so the
workload stays black-box, and because it owns PID 1 it owns the child's environment, lifetime, and
network namespace — the strongest non-bypass position short of a cluster data plane. Its price is
that the image must be rebuildable or rebaseable. The **interceptor SDK** replaces the sidecar, Envoy
filter, and eBPF entirely for development and testing; because it collapses first-time setup to an
import, it is also the project's **adoption accelerator**. The **SLIM mediation endpoint** is the
only flavor that is not on HTTP: SLIM encrypts payloads end-to-end with MLS, so no network position
can read them, and mediation means *being a SLIM endpoint* rather than intercepting one. It is also
the flavor with the strongest non-bypass story, because admission is decided by SLIM's own channel
manager and controller rather than by packet capture. See
[ADR 0007](decisions/0007-deployment-flavors.md) and
[ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md);
[`specs/traffic-paths.md`](specs/traffic-paths.md) for the five in-scope HTTP paths and
[`specs/slim-mediation.md`](specs/slim-mediation.md) for the SLIM ones.

## Operating models: white-box and black-box

Adoption does not require owning the MAS. Two models, distinguished by whether the application is
instrumented:

| | **White-box** | **Black-box** |
|---|---|---|
| MAS application is | owned and instrumented | neither owned nor instrumented |
| Trace path to CF ingestion | the application emits directly, via an **OpenTelemetry-based SDK**, mapped onto `ioc.cf.tracing.v1` (`-4hf`) | **the proxy propagates traces**, through **eBPF or Envoy filters**, emitting `TraceItem` natively |
| Semantic richness | high — tool names, arguments, intent are visible in-process | boundary-level, enriched by CF trajectory reconstruction |
| Integration effort | code change in every agent | a deployment change; no application change |
| Fits | first-party agents, product teams, dev and test | gray-box and cross-vendor MAS — IoC's stated target |

The black-box model is the adoption argument, and it is the case the architecture diagram depicts.
It is what lets an organization enforce on a MAS it did not write, and it is why trace propagation
is the proxy's responsibility and not a precondition on the workload. See
[ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md).

## Evidence

One record per mediated item, carrying the **submitted form**, the **disposition**, the **applied
form**, and the **trace ID**. A `block` record proves the upstream was never called.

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
[`specs/ce-grpc-contract.md`](specs/ce-grpc-contract.md).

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

**Status: pre-implementation.** The repository holds component structure and documentation only —
no source, build manifests, or deployment manifests yet. Component skeletons under `backend/`,
`frontend/`, `wasm/`, `sdk/`, `deployments/`, and `scripts/` each carry a README describing intended
role.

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
non-bypassability in gray-box MAS, and Cilium mediation scope.

## Repository map

| Path | Role |
|---|---|
| `backend/` | Go enforcement core: sidecar proxy, filter adapter, control plane |
| `backend/api/` | Proto/gRPC + REST contracts and generated stubs — both `ioc.ce.v1` and `ioc.cf.tracing.v1` |
| `backend/bpf/` | eBPF C for trace propagation and process discovery |
| `frontend/` | React explorer UI — evidence records and cross-hop traces |
| `wasm/` | Rust proxy-wasm `traceparent` injector |
| `sdk/` | The interceptor SDK data path, plus generated client stubs |
| `deployments/` | Helm, Docker, minikube manifests; the Cilium flavor; container-supervisor base images and compose examples; the SLIM endpoint's deployment and control-plane configuration |
| `scripts/` | Proto codegen and cluster helpers |

Each folder holds a README describing its intended contents. All are structure-only today.
