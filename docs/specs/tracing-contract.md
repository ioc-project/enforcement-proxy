# Spec — The Tracing contract and `ioc.cf.tracing.v1`

Pointer-spec for how the proxy gets traces into the fabric. The byte-level contract is
[`tracing.proto`](../../backend/api/spec/proto/ioc/cf/tracing/v1/tracing.proto); this page defines
its delivery and privacy semantics.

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
| **Black-box** | the proxy itself, via the eBPF propagator, the Envoy HTTP filter, the Wasm `traceparent` injector, or Cilium | emitted natively as `TraceItem` |

Neither path carries a **Disposition message** or decides. A trace may record the final applied
outcome after mediation; the decision itself comes over the Enforcement contract
([decision 0001](../decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)).

## `ioc.cf.tracing.v1` at a glance

- Versioned proto package **`ioc.cf.tracing.v1`**, committed so every flavor and any future emitter
  generates or vendors the same contract.
- Service **`Tracing`**, with core calls mirroring `ioc.cf.enforcement.v1`'s shape:
  - **`Ingest(stream TraceItem) → IngestAck`** — the hot path.
  - **`GetInfo() → IngestCapabilities`** — capability and metadata discovery, including which trace
    classes and item kinds an ingestion endpoint accepts.
- **Emit-only by design.** No trajectory read, no query, no notify. Reading context back is not this
  contract's job (see *Not yet specified* below).
- Covers the four trace classes the fabric collects — **LLM traces, tool calls, user interactions,
  and L9 interactions** — across the five HTTP [mediated paths](traffic-paths.md) and the
  [SLIM paths](slim-mediation.md).
- **Transport-clean**, like `ioc.cf.enforcement.v1`: no Envoy types on the wire, so the same contract serves
  sidecar+Envoy, eBPF, Cilium, the container supervisor, the interceptor SDK, and the SLIM mediation
  endpoint ([decision 0007](../decisions/0007-deployment-flavors.md)). The SLIM flavor is what makes
  this load-bearing rather than stylistic — it is not on HTTP at all.
- On SLIM, a `TraceItem` carries the **L9 `message.episode` URN** alongside the trace ID: an episode
  spans several messages and participants, which a per-hop trace ID cannot express
  ([decision 0003](../decisions/0003-traceparent-propagation-in-scope.md), amended by
  [0010](../decisions/0010-slim-mediation-endpoint-flavor.md)).

A `TraceItem` contains a stable `trace_item_id` (UUIDv7) for deduplicating a retry, W3C trace/span
context, timestamp, trace class, item kind, opaque source and destination references, transport and
route, optional L9 episode and proposed mediation-item IDs, operating model, and optional
`applied_outcome`. The outcome records the action that actually took effect, the upstream effect,
an optional machine-readable reason code, and whether it came from CF or a configured degradation.
It is evidence, not a second decision channel.

`mediation_item_id` remains absent until CF accepts that separate Enforcement-contract proposal.
Trace/span IDs remain trajectory correlation keys. This is the same correlating spine as the
[request log](request-log.md), which is the local record of the same event.

No `TraceItem` may carry a request body, headers, tool arguments, raw reason text, CE-chain detail,
or arbitrary OTel attributes. Those are local/audit concerns; the OTel-to-item mapping remains a
separate decision.

## Delivery semantics

- An `Ingest` call is a **finite client stream**: the emitter sends a bounded batch, closes the send
  stream, then receives one `IngestAck`.
- `IngestAck` lists accepted item IDs and typed rejections. A retry reuses the same `trace_item_id`;
  only a `temporary_failure` rejection is retryable.
- Emission is asynchronous and never gates enforcement. Queue capacity, retention, and backoff are
  implementation concerns, but any permanent loss must contribute to the per-operating-model trace
  completeness KPI.

## Still open

- **How CF obtains decision content for a reference-only enforcement request.** `TraceItem` is
  intentionally metadata-only: it carries no request body, tool arguments, or other decision
  content. Sending it earlier, concurrently, or waiting for its acknowledgement cannot make that
  content available to `GetDisposition`. CF must identify a distinct protected content source, or
  the Enforcement contract must change; that decision belongs to
  `ioc-scaling-enforcement-proxy-2my.2` / `ioc-scaling-enforcement-proxy-2my.4`, not this contract.
- **Where OTel spans are mapped** onto the contract in the white-box model
  (`ioc-scaling-enforcement-proxy-4hf`).

*Settled 2026-07-30:* where trajectory context enters the enforcement path
(`ioc-scaling-enforcement-proxy-m5z`). CF attaches it to the submitted item on the Enforcement
contract; emit-only stands, and the proxy gains no read surface here. See
[`enforcement-contract.md`](enforcement-contract.md).

Tracked as `ioc-scaling-enforcement-proxy-3dz.2`. Like the Enforcement contract, this one is
implemented **six times** — specifying it late means sixfold rework.

## Where it lives

The proto and generated Go/Python stubs live with the backend API surface — see
[`../../backend/api/README.md`](../../backend/api/README.md). Emitters live with the components that
produce traces: [`../../backend/bpf/`](../../backend/bpf/README.md),
[`../../wasm/`](../../wasm/README.md), and [`../../sdk/`](../../sdk/README.md).
