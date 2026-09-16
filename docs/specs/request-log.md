# Spec — Request Log

> **The December 2026 prototype's only evidence surface.** Since
> [decision 0024](../decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)
> (2026-08-31) tracing is unscheduled and nothing is emitted to CF ingestion, so this record is the
> whole of what makes a demonstrated `block` falsifiable. Two consequences for the fields below:
> `trace_id` stays required — it is a field of the **Enforcement** request and the join key, not of the
> Tracing contract — and the `TraceItem` parity requirement becomes **forward-looking design**, to be
> shaped now so parity is non-breaking when tracing is scheduled (`-06w.1`).

Every mediated in-scope item produces exactly one concise, auditable record. The log is the evidence
that a `Disposition` was obtained and applied — and, for anything other than `allow`, exactly what
the proxy changed.

## Record fields

| Field | Description |
|-------|-------------|
| Trace ID | From the W3C `traceparent` (preserved or created at ingress, from HTTP headers or SLIM message metadata). Ties hops together into a trajectory. |
| Mediation item ID *(proposed)* | Opaque, globally unique ID that the mediating component would mint once for this exact message or tool call if CF accepts `mediation_item_id`. The same value would appear in the CF submit and `TraceItem`; it would identify the item awaiting a disposition, rather than the wider trace. |
| Episode URN | Present on L9 traffic: the L9 `message.episode`. Ties the messages of one episode together, across participants, where a per-hop trace ID cannot. |
| Source | Where the item came from. On SLIM, the source name triple. |
| Destination | The intended upstream. On SLIM, the destination name triple, plus the channel name for group traffic. |
| Protocol / route | The protocol or route classification of the call — an HTTP path, or a SLIM session type (point-to-point, SLIMRPC, group) with the carried protocol (L9, A2A, MCP). |
| Item kind | `L9 message` or `tool call`. |
| Submitted form | The item as submitted to the Enforcing CF APIs. |
| Disposition | `allow` or `block` in the initial delivery; `modify` / `inject` are the deferred target ([ADR 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md)). |
| Applied form | What actually took effect. Equals the submitted form on `allow`; the amended item on `modify`; absent on `block`. |
| Injected messages | Present on `inject`: each added message, marked as fabric-origin. |
| Reason | The reason returned with the disposition. `block` and `modify` retain this field; it is optional in v1 while CF's current response carries no reason, and becomes required when CF supplies it. |
| Decision source | The CE whose verdict CFN selected, or the CFN aggregation component whose policy determined the disposition, **as reported by CFN**. The proxy has no CE-side visibility ([ADR 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). The published response carries no such field yet; ADR 0033 requires `deciding_component_identity`. |
| Operating model | `white-box` or `black-box` — how the trace reached CF ingestion. |

## Requirements

- **One record per mediated item.**
- On **`block`**, the record must reflect that the upstream call did **not** happen.
- On **`modify`**, the record must carry **both** the submitted and the applied form. This is the
  only mechanism that makes a faulty amendment detectable after the fact
  (`ioc-scaling-enforcement-proxy-9fx`), so it is a hard requirement rather than a nice-to-have.
- On **`inject`**, every added message must be attributable to the fabric, so a reader can tell it
  apart from something an agent said. On L9 the carrier already exists — `actor.id` and
  `actor.attestation` — see [`slim-mediation.md`](slim-mediation.md).
- Records are **queryable** — per-pod via the sidecar admin API, cluster-wide via the operator
  aggregator.
- Records are a primary signal source for **cognitive observability**, and must be emitted in both
  operating models. The record is the *local* form; the same event reaches the fabric as a
  `TraceItem` over the [Tracing contract](tracing-contract.md), sharing the trace ID. The two must
  not disagree.

## Coverage boundary

The log describes items that **traversed the proxy**. It must not be read as a claim about traffic
that did not: a workload able to bypass the proxy is unenforced and produces no record
(`ioc-scaling-enforcement-proxy-4fo`). Any coverage metric
derived from this log has to state that boundary.

See [decision 0003](../decisions/0003-traceparent-propagation-in-scope.md) for the trace-ID source,
[`enforcement-rules.md`](enforcement-rules.md) for how the disposition is produced and applied, and
[`tracing-contract.md`](tracing-contract.md) for how the same event reaches CF ingestion.
