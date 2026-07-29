# Architecture

<!-- kind: dynamic · source of truth: GitHub (this file), derived from the GATS instantiation architecture -->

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
    oxp["Observability / OXP"]
    store[("Cognition<br/>Store")]
  end

  user <--> agents
  agents <--> proxy
  tools <--> proxy
  agents -->|MAS telemetry| oxp

  proxy <-->|L9 messages| agents
  proxy -->|L9 messages / tool calls| enforcing
  enforcing -->|Disposition| proxy
  active <-->|Messages to/from MAS<br/>(Read-only) Tool Calling| agents

  ces --> analytics
  ces --> active
  ces --> enforcing
  analytics <-->|Query / Notify| oxp
  ces <-->|Publish / Retrieve-Notify| store
```

The proxy is the fabric's **topmost band** — everything crossing from the MAS into the fabric
passes through it. `Cognition Store` is drawn as a spine because it serves the whole Cognition
Engine layer rather than any single band.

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
   was never called.

**The proxy enforces; it does not judge.** Deciding *what* is acceptable belongs to the Cognition
Engines. Being the place where that decision takes effect belongs to us. See
[ADR 0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md).

## Signals the proxy consumes

The proxy is a consumer of fabric signals, not a source of truth:

| Source | What it provides | How the proxy uses it |
|---|---|---|
| **Observability / OXP** | Collects all traces from the MAS — LLM traces, tool calls, user interactions, L9 interactions — **reconstructs trajectories**, and builds basic (possibly semantic) metrics | Enriches what the proxy submits to the Enforcing tier with trajectory context, so a disposition can be about a conversation rather than a lone message |
| **Cognition Store** *(potentially part of OXP)* | Where all CE results are stored; CEs `Publish` findings and `Retrieve/Notify` on others' findings, so insights compound | Prior findings are context for the current interaction |
| **CF** (Cognition Fabric — the peer T3) | Collective context: knowledge graphs, memories, ontologies, beliefs | Fabric-governed context behind a disposition |
| **L9** | Message and interaction semantics | Defines what the proxy is mediating |

## Data paths (deployment flavors)

The `Disposition` contract is identical across every flavor. What differs is how the proxy gets
into the path and how traces reach OXP.

| Flavor | Mediation mechanism | Trace propagation | Target |
|---|---|---|---|
| **Sidecar + Envoy filter** *(default)* | Injected per-workload sidecar running an Envoy HTTP filter | Envoy filter preserves/creates/forwards `traceparent` | Kubernetes — the primary production target |
| **eBPF** | Host-level interception and process discovery | eBPF propagates W3C trace context across workloads | Kubernetes, where sidecar injection is unwanted |
| **Cilium** | Cilium's eBPF data plane as the interception point | Cilium-native flow visibility into OXP | Clusters standardized on Cilium |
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
| Trace path to OXP | the application emits directly, via an **OpenTelemetry-based SDK** | **the proxy propagates traces**, through **eBPF or Envoy filters** |
| Semantic richness | high — tool names, arguments, intent are visible in-process | boundary-level, enriched by OXP trajectory reconstruction |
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

We share the area with the **CF** T3 and the **OXP** T3, so both are inside our flow. The proxy is
not downstream of them; it consumes their signals while sitting in the MAS path.

## Progress against architecture

**Status: pre-implementation.** The repository holds component structure and documentation only —
no source, build manifests, or manifests yet. Component skeletons under `backend/`, `frontend/`,
`wasm/`, `sdk/`, `deployments/`, and `scripts/` each carry a README describing intended role.

| Architecture element | State |
|---|---|
| Mediation of L9 conversations + tool calling | Not started — `ioc-scaling-enforcement-proxy-qmp` |
| Enforcing CF API contract (`submit` → `Disposition`) | **Not yet specified** — the largest open item |
| Trace propagation to OXP (black-box) | Not started — `-15c`, `-3dz` |
| White-box OTel SDK path | Not started — `-3dz` |
| Sidecar + Envoy filter flavor | Not started — `-qmp`, `-9xf` |
| Cilium flavor | Not started — dedicated epic |
| Interceptor SDK flavor | Not started — dedicated epic |
| Cognition Store / CF signal consumption | Not started — `-hck` |
| Audit record | Not started — `-06w` |

See [`roadmap.md`](roadmap.md) for sequencing and [`status.md`](status.md) for the current
reporting period.

## Architectural decision records

Decisions are tracked as numbered ADRs in [`decisions/`](decisions/README.md); pending ones live
in [`discussions.md`](discussions.md), and both are indexed by
[`decision-log.md`](decision-log.md).

| ADR | Decision |
|---|---|
| [0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) | The proxy mediates L9 conversations and tool calling and applies a `Disposition` |
| [0002](decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) | eBPF and Envoy filters are the black-box trace-propagation path to OXP |
| [0003](decisions/0003-traceparent-propagation-in-scope.md) | W3C `traceparent` propagation is in scope |
| [0004](decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md) | A Cognition Engine is an out-of-process gRPC service |
| [0005](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md) | The proxy is the Enforcement node of the IoC Cognition Fabric |
| [0006](decisions/0006-initial-project-structure.md) | Initial project structure is a README-first skeleton |
| [0007](decisions/0007-deployment-flavors.md) | Four deployment flavors: sidecar+Envoy, eBPF, Cilium, interceptor SDK |
| [0008](decisions/0008-white-box-and-black-box-operating-models.md) | White-box and black-box operating models are both supported |

## Technical risks and blockers

| # | Risk / blocker | Why it matters | Tracked as |
|---|---|---|---|
| 1 | **The Enforcing CF API contract is unspecified.** No agreed shape for the submitted item or the returned `Disposition`. | Blocks the proxy core, every CE integration, and the SDK path — all four implement the same contract. | [`issues.md`](issues.md), epic `-2my` |
| 2 | **`modify` and `inject` correctness.** A wrong amendment silently falsifies an agent conversation and corrupts the trajectory OXP reconstructs. | New failure mode with no analogue in a pure allow/block design; worse than a false block because it is invisible. | [`issues.md`](issues.md) |
| 3 | **Latency on a live conversation.** Mediation plus a CE round-trip sits on the critical path. | An enforcement layer that slows agents down gets switched off. | [`issues.md`](issues.md) |
| 4 | **Non-bypassability in gray-box MAS.** A workload that routes around the proxy is unenforced. | Undermines guarantees other teams have promised on top of ours. | `-4fo`, [`discussions.md`](discussions.md) |
| 5 | **Cilium and Envoy-filter duplication.** Two eBPF-adjacent data paths risk two implementations of the same mediation logic. | Doubles maintenance if the abstraction boundary is drawn late. | [`issues.md`](issues.md) |
| 6 | **OXP / Cognition Store boundaries are moving.** The Cognition Store is "potentially part of OXP"; the split is not settled. | Determines where the proxy reads fabric context from. | `-ezb`, [`discussions.md`](discussions.md) |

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
