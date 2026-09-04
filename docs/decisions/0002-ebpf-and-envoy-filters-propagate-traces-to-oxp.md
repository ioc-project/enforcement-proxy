# 0002 — eBPF and Envoy filters are the black-box trace-propagation path to OXP

**Status:** **Superseded by [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)**
2026-07-29 · previously **Amended in place** 2026-07-29 (from "eBPF and Wasm are correlation-only,
not enforcement") · **Mechanism amended** 2026-08-28 by
[0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) — the proxy ships **no privileged eBPF
loader**, so eBPF no longer *carries* this path: propagation is the **Envoy filter plus the Wasm
injector**, and eBPF signal is **consumed** where a cluster already produces it · **Unscheduled**
2026-08-31 by [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) — the whole
tracing workstream left December, so nothing below is dated

> **The destination changed in 2026-07, and the mechanism changed in 2026-08 — read both.** Envoy
> filters (with the Wasm injector) remain the black-box trace-propagation path; **eBPF does not**,
> since [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) leaves the proxy a passive
> consumer with no loader. Traces are emitted into **Cognition Fabric ingestion** over
> the `ioc.cf.tracing.v1` Tracing contract, not to OXP. Read every "into OXP" below as "into CF
> ingestion", and see [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) and
> [`../specs/tracing-contract.md`](../specs/tracing-contract.md). The text is left as written so the
> record survives.

## Context

OXP *"collects all traces from the MAS, including LLM traces, tool calls, user interactions, L9
interactions"* and **reconstructs trajectories** from them. Those trajectories are what let a
disposition be about a conversation rather than an isolated message — so trace propagation is not
a side feature, it is an input to enforcement quality.

The question is who is responsible for getting traces there. If the answer is "the application",
enforcement only works on a MAS you own and have instrumented. That contradicts IoC's target of
*"distributed and gray-box scenarios"*, and it is the single biggest brake on adoption.

The earlier form of this ADR framed eBPF and Wasm as "correlation-only" — a negative definition
whose purpose was to protect the claim in ADR 0001 that Envoy was the sole decision point. With
0001 restated in terms of mediation and `Disposition`, that defensive framing is no longer needed
and it understates what these components are for.

## Decision

**eBPF and Envoy filters are the proxy's trace-propagation path into OXP, and they are what makes
the black-box operating model work.** They are the mechanism by which an uninstrumented MAS
becomes observable to the fabric without a line of application code changing.

- **eBPF** propagates W3C trace context across MAS workloads and discovers participating
  processes.
- **The Envoy HTTP filter** preserves an incoming `traceparent`, creates one at an ingress
  boundary when absent, and forwards it on the subsequent in-scope call.
- **The Wasm (`proxy-wasm`) filter** injects a missing `traceparent` at the Envoy AUTHN phase.
- **Cilium**, where present, carries the same propagation through its eBPF data plane
  (see [0007](0007-deployment-flavors.md)).

**They are not the disposition authority.** A `Disposition` comes from the Enforcing Cognition
Fabric APIs and is applied by the mediating component ([0001](0001-mediation-and-disposition-at-the-mas-boundary.md));
these components do not decide, and whether Cilium may also *apply* a disposition is open (see
`ioc-scaling-enforcement-proxy-gxf`).

## Consequences

- **Adoption stops requiring MAS ownership.** A black-box MAS on Kubernetes gets mediation and
  trace propagation from a deployment change alone — the argument at the centre of
  [ADR 0008](0008-white-box-and-black-box-operating-models.md).
- **Trace completeness becomes a measured KPI, split by operating model** — white-box via the
  OpenTelemetry SDK, black-box via these components. See [`../charter.md`](../charter.md).
- Enforcement quality depends on propagation quality: gaps in the trace mean OXP reconstructs a
  partial trajectory, and the Enforcing tier gets thinner context to judge on.
- These components remain **correlation-carrying, not decision-making**, so there is still exactly
  one place a disposition is applied per mediated item — the property the original ADR was
  protecting, preserved without the misleading label.
- `backend/bpf/` and `wasm/` are load-bearing components for the black-box model rather than
  optional extras carried over from the legacy design.
