# Spec — Tracing contract

**Deferred, no date.** The target is `ioc.cf.tracing.v1`, with CF as ingestion peer
([ADR 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
The historical draft proto and generated stubs are recorded in
[PR #294](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/pull/294),
`feat/cf-tracing-contract` at `d1420e4b97fbabbe2c7ee24e3c1488cd6bfde818`.
GitHub verification on 2026-10-28 found the PR **closed without merge**. Main has no emitter.
The workstream remains deferred, not cancelled; resuming it requires reviewing the draft against
current main and agreeing adoption with CF. The draft is not a demonstrated runtime integration.

## Two contracts, one counterparty

Enforcement is a blocking decision request; Tracing is target event emission.
Direct [CFN audit append](audit-persistence-settings.md) records final evidence separately from
policy decisions and the deferred tracing contract. There is no proxy-owned append service. Header propagation does not supply
decision evidence, and the proxy does not read SCOPE, trajectories or the Cognition Store.

## The exchange

Target: emit correlated `TraceItem` events to CF and receive `IngestAck`, not a disposition.
The draft includes `GetInfo`, unlike published Enforcement. Adopted schema, acknowledgements
and privacy semantics require confirmation when implementation is scheduled.

## Envoy transport correlation

Operator-managed Istio chains preserve original HTTP carriers and use a native
header-mutation bridge to expose the HCM active trace/span IDs before Go. With no
original carrier, Go consumes those IDs for correlation, strips the internal headers
and leaves wire propagation to the router. It does not infer sampling flags or
construct a replacement `traceparent`. Empty, duplicate or malformed original HTTP
carriers are not repaired by this fallback. Provider and sampling settings are unchanged.
Standalone legacy bootstraps retain their existing missing-carrier generation.

Boundary publication can use the bridged IDs as a correlation-only parent without
an invented transport carrier. Its explicit evidence-sampling policy remains independent.
Native Observe activity references are still application-owned; transport correlation
alone does not establish a valid protected activity or queryable evidence. See the
[operator configuration](../../deployments/helm/ioc-enforcement-proxy/operator.md#istio-transport-correlation)
for composition and the [validation record](../../demos/mini-kube/noa/docs/validation.md)
for deployment qualification. Source tests do not qualify live continuity.

<a id="application-oxp-evidence-path"></a>

## Application SCOPE evidence path

[ADR 0036](../decisions/0036-cfn-enforcement-contract-v1.md) selects an application activity
reference for enforcement. Application/Observe instrumentation publishes context and evidence
to SCOPE; the proxy preserves the trace/span pair in the published CF request.
CF/CE own evidence reads. This path does not depend on the deferred CF tracing emitter.

Evidence must be queryable before the decision. Ordinary completed spans, post-apply audit
and the graph triggered by `session.end` cannot alone supply a held activity.
A generated ID or telemetry flush is not proof of visibility or completeness.
Keep protocol activity context separate from transport/proxy spans; evidence scope, provenance,
privacy and readiness are specified in the
[enforcement contract](enforcement-contract.md#activity-span-reference-target).

External-reference routes forward application-owned references. Optional Envoy
boundary routes instead publish a completed proposed-activity SDK span through
OTLP/HTTP to a configured Collector before CF evaluation. This is implemented in
`backend/internal/activity`; it is not an implementation of `ioc.cf.tracing.v1`
and does not add a proxy SCOPE read client. Collector acknowledgement alone does not
prove that CF/CE can retrieve semantically sufficient evidence. See the
[activity contract](enforcement-contract.md#activity-span-reference-target).

The historical AgentBridge demo used a custom completed proposed span and OXP REST reads;
that publisher was removed on 2026-10-14. Current demo evidence comes from application/Observe
instrumentation. Rafael confirmed pre-decision evidence and exact call/session binding on
2026-10-28 (`2my.4`, `3aam` closed). That qualification does not deliver the deferred CF tracing
contract or establish production CE coverage.

## Not yet specified

Adopted CF tracing version, runtime support, OTel mapping, delivery/loss/backpressure,
ordering and parity with the [audit record](request-log.md#future-traceitem-parity).
Successful header propagation or audit append establishes none of these.
The handoff-or-hold communication to CF remains open (`-rn7`); a closed draft PR does not
establish that CF was notified or that the tracing workstream was cancelled.

## Where it lives

See the draft branch and `-3dz.2`; main owns no `ioc.cf.*` proto under `backend/api`.
[ADR 0024](../decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)
defers full tracing. [ADR 0030](../decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
requires Envoy traceparent composition without claiming trace export.
