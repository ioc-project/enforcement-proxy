# 0005 — The proxy is the Enforcement node of the IoC Cognition Fabric (L9 + OXP core)

**Status:** Accepted · **Amended** 2026-07-29 by
[0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) — the *OXP integration* objective
below is now the **CF Tracing contract**; the positioning claim is unchanged · **Naming superseded** 2026-08-13 by [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) — the Enforcement contract is now `ioc.cf.enforcement.v1`; `ioc.ce.v1` is kept below as the historical record · **Default flavor re-targeted** 2026-08-31 by [0023](0023-the-agentbridge-is-the-default-flavor.md) — this ADR's *"The Envoy filter is the default"* is retired; the **AgentBridge** is the default flavor and December's lead deliverable. The positioning claim this ADR exists to make is unchanged

## Context

Per the IoC TOME T3 intro (Jul 2026), this project is the **Enforcement Proxy** T3 within the
**Cognition Fabric for Scaling** Area, under the **Internet of Cognition (IoC)** BHAG. The
Cognition Fabric "interacts with the MAS and can enforce alignment and governance." IoC's core
is the **L9 protocol** (semantic alignment and coordination on a shared intent) working with
**OXP** (cognitive observability, integration & enrichment).

## Decision

Position and scope this project as the **Enforcement node of the Cognition Fabric**:

- The proxy is the point where the fabric **observes** MAS communication (via L9 semantics and
  cognitive observability) and **enforces** alignment and governance on it.
- **L9** and **OXP** are treated as the IoC core the proxy builds on — L9 semantic enforcement
  and cognitive observability are first-class (P1) objectives, not afterthoughts. *Amended:* the
  proxy's observability obligation is discharged against **CF ingestion**, not against OXP directly
  ([0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
- Enforcement of compliance/safety/constraints is delivered through **Cognition Engine
  guardrails** (CASA CEs, Security CEs), reached through the **Enforcing Cognition Fabric APIs**
  ([0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md)).
- The proxy **mediates** L9 conversations and tool calling and **applies the returned
  `Disposition`** — block, modify, or inject
  ([0001](0001-mediation-and-disposition-at-the-mas-boundary.md)). The Envoy filter is the default
  Kubernetes mechanism for getting in-path, not the source of the decision
  ([0007](0007-deployment-flavors.md)).

## Consequences

- The charter, epics, and roadmap are framed around IoC objectives (L9, cognitive observability,
  Cognition Fabric, guardrails), not just a generic proxy.
- L9 semantic enforcement, CF trace ingestion, and Cognition Fabric integration are all **P1**
  epics.
- Being the fabric's in-path component makes this T3 a **blocking dependency** for the Enforcing
  tier's consumers: CASA and the Detective Investigations enforcement layer cannot act on a MAS
  until the proxy is in the path (see [`../dependencies.md`](../dependencies.md)).
- The precise contracts/boundaries between the proxy and L9 and the rest of the fabric are still
  being defined — tracked in [`../discussions.md`](../discussions.md). The two contracts the proxy
  owns are named: **Enforcement** (`ioc.ce.v1`) and **Tracing** (`ioc.cf.tracing.v1`), both against
  CF ([0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
