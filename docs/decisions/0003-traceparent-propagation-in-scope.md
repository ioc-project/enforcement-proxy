# 0003 — W3C `traceparent` propagation is in scope

**Status:** Accepted · **Amended** 2026-07-29 by
[0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) — correlated traces are ingested
by **CF**, not OXP · **Amended** 2026-07-30 by
[0010](0010-slim-mediation-endpoint-flavor.md) — the carrier is transport-specific

**Delivery scope re-targeted** 2026-08-31 by
[0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) — the propagation
obligations below (preserve, create, forward, log) remain **architecture of record and in scope**, but
they carry **no December date**: the tracing workstream left the December 2026 prototype. `trace_id`
survives in the Enforcement request as the join key, so correlation *identity* is unaffected; what
left is *emission*.

## Context

To make the allow/block decision auditable and to follow a request across MAS hops, each
request needs a stable correlation ID. W3C `traceparent` is the standard carrier.

## Decision

W3C `traceparent` propagation is **in scope** for the initial release. The L7 proxy must:

1. **Preserve** a valid incoming `traceparent`.
2. **Create** one at the ingress boundary when it is absent.
3. **Forward** it on the subsequent in-scope call.
4. **Write** its trace ID to the request log.

This applies across all five MAS paths (client→agent, agent→LLM, A2A, agent→MCP, agent→TOOLS) —
see [`../specs/traffic-paths.md`](../specs/traffic-paths.md).

**The obligations are the carrier's, not HTTP's.** On HTTP the carrier is the request header; on
SLIM it is **message metadata**. Preserve, create at ingress, forward, and record are unchanged in
either case. On L9 traffic the `message.episode` URN is carried **alongside** the trace ID, because
an episode spans several messages and participants and a per-hop trace ID cannot express that. See
[0010](0010-slim-mediation-endpoint-flavor.md) and
[`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md).

## Consequences

- A single request is followable end-to-end by trace ID, through agents, LLMs, A2A, and MCP.
- Correlated traces are what CF needs to **reconstruct trajectories**, which in turn is what lets
  a `Disposition` be about a conversation rather than an isolated message
  (see [0001](0001-mediation-and-disposition-at-the-mas-boundary.md)).
- The Wasm injector and eBPF propagator carry this correlation and, in the black-box operating
  model, are the proxy's path into CF ingestion — see
  [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md),
  [0002](0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) (superseded on the destination), and
  [0008](0008-white-box-and-black-box-operating-models.md). Neither applies a disposition.
- The trace ID written to the request log and the one carried on the `ioc.cf.tracing.v1` emit are the
  same ID — that is what makes the local audit record and the fabric's trajectory the same story
  ([`../specs/tracing-contract.md`](../specs/tracing-contract.md)).
- Trace completeness is a measured KPI, reported separately for the white-box and black-box models
  (see [`../charter.md`](../charter.md)).
