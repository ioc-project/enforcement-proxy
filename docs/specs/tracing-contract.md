# Spec — Tracing contract

**Deferred, no date.** The target is `ioc.cf.tracing.v1`, with CF as the ingestion peer (ADR 0009).
A draft proto and generated stubs are recorded on the separate `feat/cf-tracing-contract` branch.
No current main component emits to it. The draft is not a demonstrated runtime integration.

## Two contracts, one counterparty

Enforcement is a blocking decision request; Tracing is target event emission. Header propagation,
audit correlation and CF content acquisition are distinct concerns. The internal audit append RPC
is proxy-owned. The proxy does not read trajectories or the Cognition Store.

## The exchange

Target: emit correlated `TraceItem` events to CF, receive `IngestAck`; no disposition returns on
this surface. The draft includes `GetInfo`, unlike the published Enforcement API. Final service,
acknowledgement and privacy semantics must be verified against the adopted draft when scheduled.

## Why the proxy emits at all

Future black-box observability needs boundary events; white-box instrumentation needs an agreed
OTel mapping. Neither exists as a current proxy emitter. Post-apply outcome events cannot provide
the exact content to a decision that precedes them. [Proposed ADR 0033](../decisions/0033-content-availability-and-item-identity-before-enforcement.md)
separately addresses content availability before enforcement.

## `ioc.cf.tracing.v1` at a glance

The recorded draft has streaming ingestion, acknowledgements, correlation and a privacy boundary.
This pointer spec does not declare a copied schema authoritative. Once adopted, pin its location,
version and field mapping to the [audit record](request-log.md#future-traceitem-parity).

## Not yet specified

Adopted version, CF runtime support, OTel mapping, delivery/loss/backpressure behavior, event ordering
and final field parity. None should be implied by a traceparent header or a successful audit append.
The merge-or-hold communication to CF stays open (`-rn7`) even while implementation is deferred.

## Where it lives

See the recorded draft branch and `-3dz.2`. No `ioc.cf.*` proto is owned by `backend/api` on main.
[ADR 0024](../decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) defers full
tracing. [ADR 0030](../decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
requires the implemented Envoy traceparent composition without claiming trace export.
