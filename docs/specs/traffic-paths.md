# Spec — Mediated Paths

What the proxy sits in the path of. "All communication" means all configured, in-scope application
traffic — a workload that can bypass the proxy is not enforced.

## What is mediated

The architecture states the proxy *"mediates all L9 conversations and tool calling."* Those are the
two **interaction classes**; the HTTP paths below are how they appear on the wire.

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

The mediated set is identical across all five deployment flavors; only the mechanism differs. See
[decision 0007](../decisions/0007-deployment-flavors.md).

| Flavor | Mechanism | Target |
|---|---|---|
| Sidecar + Envoy filter | Injected per-workload sidecar | Kubernetes (default) |
| eBPF | Host-level interception | Kubernetes without sidecar injection |
| Cilium | Cilium eBPF data plane | Cilium-standardized clusters |
| Container supervisor | PID 1 inside the agent's container, owning and mediating the agent process | Containerized MAS without Kubernetes |
| Interceptor SDK | In-process interception of outbound calls | Development and testing |

The container-supervisor flavor is the one place where **which interception mode applies is still
open**: setting proxy environment variables for the child is delegation and a client library may
ignore it, while redirecting inside the container's network namespace is transparent and cannot be
bypassed. Since a workload that can bypass the proxy is not enforced, this is a shipping question,
not a tuning one — `ioc-scaling-enforcement-proxy-df5.1`.

## Trace propagation alongside mediation

Every mediated path also carries W3C `traceparent` so CF can reconstruct the trajectory. Which
component does that depends on the operating model — the application's OpenTelemetry SDK in
[white-box](../glossary.md#white-box), or the proxy's eBPF/Envoy filters in
[black-box](../glossary.md#black-box). Both emit into CF ingestion over the
[Tracing contract](tracing-contract.md). See
[decision 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) and
[decision 0008](../decisions/0008-white-box-and-black-box-operating-models.md).

## Boundaries / needs design

TLS interception, HTTP `CONNECT`, non-HTTP protocols, and bypass prevention are **not** covered and
require explicit design before they can be claimed. See the
[charter's out-of-scope list](../charter.md) and `ioc-scaling-enforcement-proxy-4fo`.
