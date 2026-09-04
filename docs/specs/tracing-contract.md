# Spec — The Tracing contract and `ioc.cf.tracing.v1`

> **Not a December 2026 deliverable.** Since
> [decision 0024](../decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)
> (2026-08-31) the whole tracing workstream is unscheduled — **this spec included** (`-3dz.2`, which
> had been dated 2026-10-02). Everything below remains **architecture of record**: the destination is
> still CF ingestion and not OXP ([decision 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)),
> and this is *deferred, not dropped*. Two things to keep straight while it waits — the December
> prototype's evidence is the **audit record** ([`request-log.md`](request-log.md)), and `trace_id`
> lives in the **Enforcement** request as the join key, so correlation *identity* survives December
> even though *emission* does not.

Pointer-spec for how the proxy gets traces into the fabric. The byte-level contract is committed
with the proto sources when the API lands.

## Two contracts, one counterparty

The proxy has exactly two outbound obligations to the Cognition Fabric, and every deployment flavor
implements both:

| Contract | Wire form | Direction | Carries | Spec |
|---|---|---|---|---|
| **Enforcement** | `ioc.cf.enforcement.v1` | request/response — the proxy waits for an answer before the item takes effect | a **reference** to the mediated L9 message or tool call — identifiers, not content ([decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)) — and the returned `Disposition` | [`enforcement-contract.md`](enforcement-contract.md) |
| **Tracing** | `ioc.cf.tracing.v1` | **emit-only** — nothing comes back but an acknowledgement | correlated trace items for every mediated interaction, in both operating models | this page |

They are deliberately symmetric in shape so both are learned once, and they go to the same place:
**CF**. The proxy does **not** emit to OXP — see
[decision 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md), which
supersedes [0002](../decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) on that
point.

## The exchange

```
proxy  ──  TraceItem stream  ──▶  CF ingestion  ──▶  trajectory reconstruction  ──▶  CEs
proxy  ◀──────  IngestAck  ──────┘
```

**CF owns ingestion and trajectory reconstruction.** We emit; we do not reconstruct, store, or query
traces. The `IngestAck` is the **only** value this contract returns — an acknowledgement, not
context. Reconstructed trajectories go to the **CEs**, and reach a decision because CF attaches them
to the submitted item on the Enforcement contract.

## Why the proxy emits at all

Trace propagation is not a side feature — it is an input to enforcement quality. A
[trajectory](../glossary.md#trajectory) is the semantic unit above a single trace, and it is what
lets a `Disposition` be about a conversation rather than an isolated message. Gaps in propagation
mean a partial trajectory and thinner context for the deciding CE.

Both operating models terminate at this contract
([decision 0008](../decisions/0008-white-box-and-black-box-operating-models.md)):

| Operating model | Who produces the trace | How it reaches CF ingestion |
|---|---|---|
| **White-box** | the instrumented MAS application, via an OpenTelemetry-based SDK | OTel spans mapped onto `TraceItem` — the mapping point is open (`ioc-scaling-enforcement-proxy-4hf`) |
| **Black-box** | the proxy itself, via the **Envoy HTTP filter and the Wasm `traceparent` injector** — plus Cilium-native flow visibility on that flavor | emitted natively as `TraceItem` |

*Corrected 2026-09-04: the black-box row read "via **the eBPF propagator**, the Envoy HTTP filter, the
Wasm `traceparent` injector, or Cilium". Since
[decision 0018](../decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) (2026-08-28) the
proxy ships **no privileged eBPF loader** and only* consumes *eBPF-derived signal, and propagation —
writing trace context into traffic that does not carry it — requires a loaded program with no passive
form. So black-box propagation is carried by the Envoy filter and the Wasm injector **alone**, which
[`traffic-paths.md`](traffic-paths.md) has stated correctly since that date. eBPF may still enrich
process discovery where a cluster produces the signal; it never carries this path.*

Neither path carries a disposition. These components propagate and observe; the decision comes over
the Enforcement contract ([decision 0001](../decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)).

## `ioc.cf.tracing.v1` at a glance

- Versioned proto package **`ioc.cf.tracing.v1`**, committed so every flavor and any future emitter
  generates or vendors the same contract.
- Core calls, mirroring `ioc.cf.enforcement.v1`'s shape:
  - **`Ingest(stream TraceItem) → IngestAck`** — the hot path.
  - **`GetInfo() → IngestCapabilities`** — capability and metadata discovery, including which trace
    classes and item kinds an ingestion endpoint accepts.
- **Emit-only by design.** No trajectory read, no query, no notify. Reading context back is not this
  contract's job (see *Not yet specified* below).
- Covers the four trace classes the fabric collects — **LLM traces, tool calls, user interactions,
  and L9 interactions** — across the five HTTP [mediated paths](traffic-paths.md) and the
  [SLIM paths](slim-mediation.md).
- **Transport-clean**, like `ioc.cf.enforcement.v1`: no Envoy types on the wire, so the same contract serves
  sidecar+Envoy, eBPF, Cilium, the container supervisor, the interceptor SDK, and the AgentBridge ([decision 0007](../decisions/0007-deployment-flavors.md)). The SLIM flavor is what makes
  this load-bearing rather than stylistic — it is not on HTTP at all.
- On SLIM, a `TraceItem` carries the **L9 `message.episode` URN** alongside the trace ID: an episode
  spans several messages and participants, which a per-hop trace ID cannot express
  ([decision 0003](../decisions/0003-traceparent-propagation-in-scope.md), amended by
  [0010](../decisions/0010-slim-mediation-endpoint-flavor.md)).

A `TraceItem` is expected to carry, at minimum, the W3C trace and span IDs, the item kind (`L9
message` or `tool call`), source and destination, the trace class, the operating model, and the
`Disposition` that was applied. The Enforcement Proxy's chosen `mediation_item_id` proposal would
add an item key minted once by the mediating component, which CF could use to resolve the
reference-only Enforcement submit if it agrees. Trace/span IDs remain the trajectory correlation
keys. This is the same correlating spine as the
[request log](request-log.md), which is the local record of the same event.

## Not yet specified

- **The `TraceItem` message shape**, including how much submitted-item content travels with it and
  what must be redacted before it leaves the workload.
- **Streaming, batching, acknowledgement, and backpressure semantics.**
- **Behavior when ingestion is unavailable.** Emission must never block the enforcement path, so the
  choice is between buffering, dropping with a counter, or degrading — and whichever is chosen has
  to be visible in the trace-completeness KPI rather than hidden by it.
- **Where OTel spans are mapped** onto the contract in the white-box model
  (`ioc-scaling-enforcement-proxy-4hf`).

*Settled 2026-07-30:* where trajectory context enters the enforcement path
(`ioc-scaling-enforcement-proxy-m5z`). CF attaches it to the submitted item on the Enforcement
contract; emit-only stands, and the proxy gains no read surface here. See
[`enforcement-contract.md`](enforcement-contract.md).

Tracked as `ioc-scaling-enforcement-proxy-3dz.2`. Like the Enforcement contract, this one is
implemented **six times** — specifying it late means sixfold rework.

## Where it lives

The proto and generated adapter live with the backend API surface — see
[`../../backend/api/README.md`](../../backend/api/README.md). Emitters live with the components that
produce traces: [`../../backend/bpf/`](../../backend/bpf/README.md),
[`../../wasm/`](../../wasm/README.md), and [`../../sdk/`](../../sdk/README.md).
