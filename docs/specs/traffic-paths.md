# Spec — Mediated Paths

What the proxy sits in the path of. "All communication" means all configured, in-scope application
traffic — a workload that can bypass the proxy is not enforced.

## What is mediated

The architecture states the proxy *"mediates all L9 conversations and tool calling."* Those are the
two **interaction classes**; the HTTP paths below are how they appear on the wire. The same two
classes carried over SLIM are specified in [`slim-mediation.md`](slim-mediation.md) — same classes,
same loop, a different transport.

| Class | What it is | Why it is mediated |
|---|---|---|
| **L9 conversations** | Semantic alignment and coordination messages between agents on a shared intent. The **L9 interaction is the unit of governance** — an `inject` disposition adds messages *into* one. | This is where misalignment happens, and where a disposition can change the outcome. |
| **Tool calling** | An agent invoking a tool or MCP server. | Where an off-intent or unsafe action takes effect irreversibly. |

## In-scope HTTP paths

| # | Path | Description |
|---|------|-------------|
| 1 | client → agent | A caller reaching an agent. Includes user interactions, which are one of the four trace classes the fabric collects. |
| 2 | agent → external LLM | An agent calling an external model provider. |
| 3 | agent → agent (A2A) | Agent-to-agent communication; carries L9 messages. |
| 4 | agent → MCP server | An agent calling an MCP server or tool. |
| 5 | agent → TOOLS | Tool calling within the MAS boundary. |

## Interception modes

A first-class architecture dimension, independent of the deployment flavor below:

- **Delegation (explicit)** — traffic is routed through the proxy on purpose. Requires a configurable
  caller.
- **Transparent** — the proxy is placed beside the workload and captures traffic without the caller
  targeting it explicitly. Required for [black-box](../glossary.md#black-box) MAS, where agents
  cannot be reconfigured — so it is the default case, not the exotic one.

Whichever mode delivers the traffic, the mediating component **buffers** the item before submitting
it: the whole L9 message or tool call has to be in hand for `modify` to be possible at all. See
[`enforcement-rules.md`](enforcement-rules.md).

## How the proxy gets in-path

Across the five HTTP flavors the mediated set is identical and only the mechanism differs. The
**AgentBridge** is the exception that proves the split: it mediates a different transport, so it has
its own spec. See [decision 0007](../decisions/0007-deployment-flavors.md).

| Flavor | Mediation adapter | Arrival | Target |
|---|---|---|---|
| **AgentBridge** *(default)* | A SLIM application terminating sessions on both sides — see [`slim-mediation.md`](slim-mediation.md) | **Declared** | MAS communicating over SLIM |
| Sidecar + Envoy filter | Envoy filter adapter — injected per-workload sidecar | Transparent | Kubernetes, **the primary production substrate** |
| Container supervisor | Supervisor adapter — PID 1 inside the agent's container, owning and mediating the agent process | Transparent | Containerized MAS without Kubernetes |
| Cilium | Cilium adapter — Cilium eBPF data plane | Transparent | Cilium-standardized clusters |
| eBPF | Host-level interception | Transparent | Kubernetes without sidecar injection |
| Interceptor SDK | In-process interception of outbound calls | Cooperative | Development and testing |

Since [decision 0021](../decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) the
**mediation adapter is the only per-flavor component** — it terminates arrival and expresses `block`
in the local transport, and everything beneath it is one implementation. The rows are ordered by
delivery: the **AgentBridge is the default flavor** since
[decision 0023](../decisions/0023-the-agentbridge-is-the-default-flavor.md), while Kubernetes remains
the primary production substrate. Only the AgentBridge is **declared** — the peer's name resolves to
it; the others are transparent, so the agent addresses the real peer.

**The container supervisor is transparent-only.** It redirects inside the container's own network
namespace and cannot be bypassed by its child; the delegated environment-variable mode — where a
client library that ignores proxy configuration would bypass enforcement silently — **does not
ship**. Because a workload that can bypass the proxy is not enforced, this was a shipping question
rather than a tuning one, and it is settled that way: where a host refuses the added capability the
supervisor requires, the flavor is **unavailable** rather than degraded to a weaker mode
([decision 0017](../decisions/0017-the-container-supervisor-mediates-transparently-only.md),
2026-08-28, closing `ioc-scaling-enforcement-proxy-df5.1`).

Delegation remains a legitimate way for traffic to reach the **sidecar** flavor, where the pod — not
a client library — decides the routing. What 0017 forbids is the supervisor depending on its child's
cooperation to be in the path at all.

For the constraints, degradation modes, and non-bypassability posture of each of these flavors —
including why eBPF is additive rather than an independent alternative to the sidecar, and the
Cilium flavor's mediate-vs-observe-only open question — see
[`../architecture.md`](../architecture.md#deployment-environments-constraints-and-degradation-modes).

## Trace propagation alongside mediation

Every mediated path also carries W3C `traceparent` so CF can reconstruct the trajectory. Which
component does that depends on the operating model — the application's OpenTelemetry SDK in
[white-box](../glossary.md#white-box), or the proxy's Envoy filter and Wasm injector in
[black-box](../glossary.md#black-box). Both emit into CF ingestion over the
[Tracing contract](tracing-contract.md). See
[decision 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) and
[decision 0008](../decisions/0008-white-box-and-black-box-operating-models.md).

**eBPF does not propagate here.** Since
[decision 0018](../decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) (2026-08-28) the
proxy ships no privileged eBPF loader and only *consumes* eBPF-derived signal produced by tooling it
does not own. Black-box propagation is carried by the Envoy filter and the Wasm injector alone, which
[`../architecture.md`](../architecture.md) already held sufficient on the sidecar flavor.

## Boundaries / needs design

TLS interception, HTTP `CONNECT`, non-HTTP protocols **other than SLIM**, and bypass prevention are
**not** covered and require explicit design before they can be claimed. See the
[charter's out-of-scope list](../charter.md) and `ioc-scaling-enforcement-proxy-4fo`.

**SLIM is designed and no longer a boundary.** It is mediated by a terminating endpoint rather than
an interception point, so it does not appear as a row in the HTTP table above; its paths, topologies,
and disposition semantics live in [`slim-mediation.md`](slim-mediation.md), and the reasoning is
[decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md).

**But the SLIM flavor's coverage stops at SLIM.** An agent in a SLIM MAS calling an external model
provider does so over HTTPS — path 2 above — and that call never enters a SLIM session, so the
AgentBridge cannot see it. Rather than specify a composed HTTP position beside it,
[decision 0019](../decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)
(2026-08-28) places **agent-to-LLM HTTP(S) outside the SLIM flavor's coverage boundary**: it is not
mediated, produces no `Disposition` and no audit record, and is **not counted as enforced** in the
demo narrative or the mediation-coverage KPI. The five HTTP paths above are unchanged for the HTTP
flavors, subject to the TLS and `CONNECT` boundary that has always applied to them — which is also
why covering that leg was never reachable without the explicit design this section already gates.

**Containment is not coverage.** Since
[decision 0022](../decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md) (2026-08-31)
the AgentBridge flavor may optionally run a **containment layer** — a kernel-enforced egress
allow-list plus a single userspace SOCKS5 exit gate — which constrains *where* that uncovered leg can
reach. It never terminates TLS, so it does not touch the boundary this section draws: the leg still
produces no `Disposition` and no audit record, and is still not counted as enforced. TLS interception
and `CONNECT` remain undesigned and remain gated on `ioc-scaling-enforcement-proxy-4fo`.
