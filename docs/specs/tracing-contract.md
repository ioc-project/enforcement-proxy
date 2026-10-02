# Spec — Tracing contract

**Deferred, no date.** The target is `ioc.cf.tracing.v1`, with CF as ingestion peer
([ADR 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
A draft proto and generated stubs live on `feat/cf-tracing-contract`; main has no emitter.
The draft is not a demonstrated runtime integration.

## Two contracts, one counterparty

Enforcement is a blocking decision request; Tracing is target event emission.
The proxy-owned audit append RPC is separate from both. Header propagation does not supply
decision evidence, and the proxy does not read OXP, trajectories or the Cognition Store.

## The exchange

Target: emit correlated `TraceItem` events to CF and receive `IngestAck`, not a disposition.
The draft includes `GetInfo`, unlike published Enforcement. Adopted schema, acknowledgements
and privacy semantics require confirmation when implementation is scheduled.

## Application OXP evidence path

[ADR 0036](../decisions/0036-cfn-enforcement-contract-v1.md) selects an application activity
reference for enforcement. Application/Observe instrumentation publishes context and evidence
to OXP; the proxy preserves the trace/span pair in the proposed CF request.
CF/CE own evidence reads. This path does not depend on the deferred CF tracing emitter.

Evidence must be queryable before the decision. Ordinary completed spans, post-apply audit
and the graph triggered by `session.end` cannot alone supply a held activity.
A generated ID or telemetry flush is not proof of visibility or completeness.
Keep protocol activity context separate from transport/proxy spans; evidence scope, provenance,
privacy and readiness are specified in the
[enforcement contract](enforcement-contract.md#activity-span-reference-target).

The unmerged local experiment forwards references but emits no proposed evidence.
The local AgentBridge demo used a
custom completed proposed span and current OXP REST reads. It did not qualify trace-pair
validation, held-request integrity, complete semantic evidence or production latency.

## Not yet specified

Adopted CF tracing version, runtime support, OTel mapping, delivery/loss/backpressure,
ordering and parity with the [audit record](request-log.md#future-traceitem-parity).
Successful header propagation or audit append establishes none of these.
The merge-or-hold communication to CF remains open (`-rn7`).

## Where it lives

See the draft branch and `-3dz.2`; main owns no `ioc.cf.*` proto under `backend/api`.
[ADR 0024](../decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)
defers full tracing. [ADR 0030](../decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
requires Envoy traceparent composition without claiming trace export.
