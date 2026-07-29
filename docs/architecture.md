# Architecture

<!-- kind: source · source of truth: GitHub (this file), derived from the GATS instantiation architecture -->

The Enforcement Proxy is the **in-path component of the IoC Cognition Fabric**. It sits on the MAS
boundary, mediates all L9 conversations and tool calling, and applies the `Disposition` returned
by the Enforcing Cognition Fabric APIs. This page is the architecture of record; the "why" behind
each choice lives in [`decisions/`](decisions/README.md).

## The picture

```mermaid
flowchart TB
  user(["User"])

  subgraph MAS["MAS — Multi-Agent System"]
    direction LR
    tools(["TOOLS"])
    agents["Agent cluster<br/>(A2A mesh)"]
  end

  subgraph FABRIC["IoC Cognition Fabric"]
    direction TB
    proxy["<b>Enforcement Proxy (sidecar)</b>"]
    active["Active CF APIs"]
    enforcing["Enforcing CF APIs"]
    ces["Cognition Engines<br/>Security Detections · Security Investigations · CASA"]
    analytics["Analytics CF APIs"]
    ingest["CF ingestion<br/>traces → trajectories"]
    store[("Cognition<br/>Store")]
  end

  user <--> agents
  agents <--> proxy
  tools <--> proxy
  agents -.->|white-box only:<br/>MAS telemetry via OTel SDK| ingest

  proxy <-->|L9 messages| agents
  proxy -->|<b>Enforcement</b><br/>L9 messages / tool calls| enforcing
  enforcing -->|Disposition| proxy
  proxy -->|<b>Tracing</b> ioc.cf.tracing.v1<br/>emit-only| ingest
  active <-->|Messages to/from MAS<br/>(Read-only) Tool Calling| agents

  ces --> analytics
  ces --> active
  ces --> enforcing
  analytics <-->|Query / Notify| ingest
  ces <-->|Publish / Retrieve-Notify| store
```

The proxy is the fabric's **topmost band** — everything crossing from the MAS into the fabric
passes through it. `Cognition Store` is drawn as a spine because it serves the whole Cognition
Engine layer rather than any single band.

The proxy has exactly **two outbound contracts**, both to CF: **Enforcement** (`ioc.ce.v1`,
request/response — it waits for a `Disposition`) and **Tracing** (`ioc.cf.tracing.v1`, emit-only —
correlated traces into CF ingestion). It does not talk to OXP; ingestion and trajectory
reconstruction are CF surfaces. See
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md),
[`specs/ce-grpc-contract.md`](specs/ce-grpc-contract.md), and
[`specs/tracing-contract.md`](specs/tracing-contract.md).

## The three API tiers are a capability ladder

This is the load-bearing idea in the architecture. The fabric exposes three tiers to Cognition
Engines, and they differ by how much they are allowed to do:

| Tier | Reads MAS data | Talks to the MAS | Changes what the MAS does | Needs the proxy in-path | Named consumers |
|---|---|---|---|---|---|
| **Analytics CF APIs** | yes | **no** | no | no | Security Detections, CASA |
| **Active CF APIs** | yes | yes — messages; tool calling is **read-only** | no | no | fact-checking CE, Interrogation for Detective Agent CE |
| **Enforcing CF APIs** | yes | yes | **yes — block / modify / inject** | **yes** | Detective Investigations enforcement layer, CASA |

The architecture is explicit that the Enforcing tier *"need[s] the enforcement proxy to be
in-the-middle of the agent interaction and have the ability to determine what to do
(block/modify)."* That constraint is why this project exists: the Enforcing tier is the only tier
that can act on a MAS, and the only one that cannot be built without an in-path component.

## The core contract: submit and disposition

For every mediated L9 message or tool call:

1. **Mediate.** The proxy is in the path of the interaction, so the item is available before it
   takes effect.
2. **Submit.** The proxy sends the `L9 messages / tool calls` item through the Enforcing
   Cognition Fabric APIs.
3. **Disposition.** The tier returns a `Disposition`, which is one of:
   - **allow** — forward unchanged;
   - **block** — the upstream call or message delivery does not happen, and the caller gets a
     clear denial;
   - **modify** — the item is amended and the amended form is what takes effect;
   - **inject** — one or more additional messages are added to the L9 interaction.
4. **Apply.** The proxy enacts the disposition. It does not second-guess it.
5. **Record.** One audit record per mediated interaction: what was submitted, what came back,
   what was applied, and the correlating trace ID. For a block, the record must show the upstream
   was never called. The same event is **emitted to CF ingestion** as a `TraceItem` over the Tracing
   contract, sharing that trace ID — asynchronously, so it never gates step 4.

**The proxy enforces; it does not judge.** Deciding *what* is acceptable belongs to the Cognition
Engines. Being the place where that decision takes effect belongs to us. See
[ADR 0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md).

## Signals the proxy consumes

The proxy is a consumer of fabric signals, not a source of truth:

| Source | What it provides | How the proxy uses it |
|---|---|---|
| **CF ingestion / trajectory reconstruction** | Ingests all traces from the MAS — LLM traces, tool calls, user interactions, L9 interactions — **reconstructs trajectories**, and builds basic (possibly semantic) metrics | Trajectory context makes a disposition about a conversation rather than a lone message. The proxy **emits** here over the Tracing contract; because that contract is emit-only, how the context comes *back* is open (`ioc-scaling-enforcement-proxy-m5z`) |
| **Cognition Store** | Where all CE results are stored; CEs `Publish` findings and `Retrieve/Notify` on others' findings, so insights compound | Prior findings are context for the current interaction |
| **CF** (Cognition Fabric — the peer T3) | Collective context: knowledge graphs, memories, ontologies, beliefs | Fabric-governed context behind a disposition |
| **L9** | Message and interaction semantics | Defines what the proxy is mediating |

## Data paths (deployment flavors)

Both contracts are identical across every flavor — same `Disposition` semantics, same
`ioc.cf.tracing.v1` emit. What differs is how the proxy gets into the path and which component
carries trace context.

| Flavor | Mediation mechanism | Trace propagation | Target |
|---|---|---|---|
| **Sidecar + Envoy filter** *(default)* | Injected per-workload sidecar running an Envoy HTTP filter | Envoy filter preserves/creates/forwards `traceparent` | Kubernetes — the primary production target |
| **eBPF** | Host-level interception and process discovery | eBPF propagates W3C trace context across workloads | Kubernetes, where sidecar injection is unwanted |
| **Cilium** | Cilium's eBPF data plane as the interception point | Cilium-native flow visibility into CF ingestion | Clusters standardized on Cilium |
| **Interceptor SDK** | In-process interception of outbound calls | In-process `traceparent` propagation | Development, testing, notebooks, demos |

**Kubernetes is the primary target** because that is where production MAS deployments run. The
**Cilium flavor** is a first-class target, not a variant of the eBPF path — it trades a
per-workload sidecar for enforcement as a property of the cluster data plane. The **interceptor
SDK** replaces the sidecar, Envoy filter, and eBPF entirely for development and testing; because
it collapses first-time setup to an import, it is also the project's **adoption accelerator**.
See [ADR 0007](decisions/0007-deployment-flavors.md).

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

The black-box model is the adoption argument. It is what lets an organization enforce on a MAS it
did not write, and it is why trace propagation is the proxy's responsibility and not a
precondition on the workload. See [ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md).

## Alignment to the BHAG architecture

The proxy is the **Enforcement** block of the **Cognition Fabric for Scaling** area, under the
**IoC** BHAG. The architecture we implement against is the **GATS instantiation** — GATS being the
IoC **Cognitive Governance** area — worked through the **Detective-Agent** use case.

- **Shared Context** (the fabric's theme) — we read the fabric's collective context and the
  Cognition Store rather than maintaining our own.
- **Collective Innovation** (Cognitive Governance's theme) — CEs act as accelerators or
  guardrails; the proxy is the mechanism through which guardrail CEs *"enforce compliance, safety,
  and constraints."*
- **Shared Intent** (the L9 core's theme) — the L9 interaction is the unit we mediate.

We share the area with the **CF** T3 and the **OXP** T3. Our contracts are with **CF** — both the
Enforcement and Tracing contracts terminate there
([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)) — so OXP is an
area peer without a direct interface to us. The proxy is not downstream of either; it consumes
fabric signals while sitting in the MAS path.

## Progress against architecture

**Status: pre-implementation.** The repository holds component structure and documentation only —
no source, build manifests, or manifests yet. Component skeletons under `backend/`, `frontend/`,
`wasm/`, `sdk/`, `deployments/`, and `scripts/` each carry a README describing intended role.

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
ingestion contract, correctness of `modify` and `inject`, live-path latency, non-bypassability in
gray-box MAS, Cilium mediation scope, and where trajectory context enters the enforcement path now
that Tracing is emit-only.

## Repository map

| Path | Role |
|---|---|
| `backend/` | Go enforcement core: sidecar proxy, filter adapter, control plane |
| `backend/api/` | Proto/gRPC + REST contracts and generated stubs |
| `backend/bpf/` | eBPF C for trace propagation and process discovery |
| `frontend/` | React explorer UI — audit records and cross-hop traces |
| `wasm/` | Rust proxy-wasm `traceparent` injector |
| `sdk/` | Interceptor SDKs and generated client stubs |
| `deployments/` | Helm, Docker, minikube manifests; Cilium flavor |
| `scripts/` | Proto codegen and cluster helpers |

Each folder holds a README describing its intended contents. All are structure-only today.
