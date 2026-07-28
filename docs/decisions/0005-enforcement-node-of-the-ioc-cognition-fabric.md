# 0005 — The proxy is the Enforcement node of the IoC Cognition Fabric (L9 + OXP core)

**Status:** Accepted

## Context

Per the IoC TOME T3 intro (Jul 2026), this project is the **Enforcement Proxy** T3 within the
**Cognition Fabric for Scaling** Area, under the **Internet of Cognition (IoC)** BHAG. The
Cognition Fabric "interacts with the MAS and can enforce alignment and governance." IoC's core
is the **L9 protocol** (semantic alignment and coordination on a shared intent) working with
**OXP** (cognitive observability, integration & enrichment).

## Decision

Position and scope this project as the **Enforcement node of the Cognition Fabric**:

- The proxy is the point where the fabric **observes** MAS communication (via L9 semantics and
  OXP cognitive observability) and **enforces** alignment and governance on it.
- **L9** and **OXP** are treated as the IoC core the proxy builds on — L9 semantic enforcement
  and OXP integration are first-class (P1) objectives, not afterthoughts.
- Enforcement of compliance/safety/constraints is delivered through **Cognition Engine
  guardrails** (CASA CEs, Security CEs) over the `ioc.ce.v1` contract
  ([0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md)).
- The transport-level mechanism remains the L7 Envoy filter as the sole allow/block point
  ([0001](0001-l7-envoy-sole-enforcement-point.md)); L9 and CE decisions ride on top of it.

## Consequences

- The charter, epics, and roadmap are framed around IoC objectives (L9, OXP, Cognition Fabric,
  guardrails), not just a generic proxy.
- L9 semantic enforcement and OXP integration become P1 epics; Cognition Fabric integration is
  a P2 epic.
- The precise contracts/boundaries between the proxy and L9, OXP, and the rest of the fabric
  are still being defined — tracked in [`open-questions.md`](open-questions.md).
