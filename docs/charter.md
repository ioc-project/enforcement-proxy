# Team Charter — Enforcement Proxy (T3)

> **Status: DRAFT.** Follows the T3 `charter.md` template. Items marked _(confirm)_ are
> team/Area-lead decisions to settle before presenting the T3 proposal. Aligns with the
> IoC TOME T3 intro (Jul 2026).

## Alignment

- **BHAG:** Internet of Cognition (IoC).
- **Area:** Cognition Fabric for Scaling. This T3 builds the **Enforcement** node of the
  Cognition Fabric — the fabric interacts with the MAS and enforces alignment and governance
  through this proxy.
- **Shared Area:** we share the Cognition Fabric for Scaling Area with the **CF** T3 (the
  Cognition Fabric itself — Cognition Store, COGS CE, interaction plane) and the **OXP** T3.
  Both the fabric and OXP are part of our enforcement flow, not downstream consumers.
- **T3:** Enforcement Proxy (Jean, Corentin, Rafa).
- **Market Making (9+ mo) vs Market Serving (6 mo):** _Market Making (confirm)_ — foundational
  IoC infrastructure, not a near-term serving deliverable.

The IoC core is the **L9 protocol** (semantic alignment and coordination of a MAS on a shared
intent) working together with **OXP** (cognitive observability, integration & enrichment). The
Enforcement Proxy is where the fabric observes MAS communication (via L9 semantics and OXP)
and enforces alignment/governance (via Cognition Engine guardrails).

## Problem Statement

Multi-agent systems increasingly coordinate across agents, external LLMs, and MCP servers in
distributed, gray-box settings where cognitive communication and control are **not** properties
a developer can design in from scratch. There is no single, trustworthy point to observe that
communication and enforce alignment, safety, and governance on it before it takes effect —
so unsafe or misaligned agent behavior cannot be reliably prevented or audited.

## Goals

Concrete outcomes that mean this effort has won:

1. A single, visible, auditable **enforcement point** at the MAS communication boundary that
   can allow or block in-scope communication before it reaches its destination.
2. **L9 semantic enforcement**: the proxy enforces L9-derived alignment/governance decisions,
   not just message-level allow/block.
3. **OXP integration**: intercepted MAS communication produces cognitive-observability signals
   in OXP, and OXP enrichment informs enforcement.
4. **Cognition Engine guardrails**: CASA/Security CEs plug in over `ioc.ce.v1` to enforce
   compliance, safety, and constraints.
5. The proxy operates as the **Enforcement node of the Cognition Fabric** — reading the
   fabric's shared context (Cognition Store, COGS CE, interaction plane) and applying
   fabric-governed decisions — deployable across MAS workloads.

## KPIs

_Define the metric first, then a quantitative target with a timeframe (confirm targets with
Area leads):_

- **Enforcement coverage** — % of in-scope MAS communication (across the four paths) that
  traverses the proxy and is subject to a decision. _(target + date: confirm)_
- **Auditability** — % of intercepted requests with a complete, trace-correlated audit record
  (the 12-midnight / "if TOME can't trace it, it didn't happen" test applied to enforcement).
  _(target: confirm)_
- **Cognitive observability** — MAS communication surfaced in OXP with end-to-end trace
  correlation. _(target: confirm)_
- **Guardrail latency** — added latency of a CE-guardrail decision on the request path.
  _(target: confirm)_

Roadmap to the metrics: the P1 epics (enforcement core, request logging, trace correlation,
L9 semantic enforcement, OXP integration, and Cognition Fabric integration) establish coverage,
auditability, cognitive observability, and the shared-area fabric flow; the P2 epics (CE
integration, control plane, explorer UI, deployments) mature guardrails and scale. See
[`roadmap.md`](roadmap.md).

## Assumptions & Boundaries

- The **L7 Envoy HTTP filter/proxy is the sole allow/block decision point**; eBPF and Wasm are
  **correlation-only** (see [decisions](decisions/README.md)).
- L9 and OXP are the IoC core the proxy builds on; their contracts/boundaries with this proxy
  are still being defined (see [open questions](decisions/open-questions.md)).
- Out of scope for the initial release: advanced policy beyond a simple local rule + CE
  guardrails, TLS interception, HTTP `CONNECT`, non-HTTP protocols, and bypass prevention —
  each needs explicit design.
- A workload that can bypass the proxy is not enforced.

## Blast Radius

The proxy sits on the live MAS communication path. **Success**: a trustworthy, auditable
control point that lets IoC scale MAS safely. **Failure or being wrong**: false blocks break
legitimate agent coordination, or missed enforcement lets unsafe/misaligned communication
through — and a bypassable or unobserved path undermines every governance guarantee built on
top. Enforcement correctness and non-bypassability are therefore first-order concerns.

## Optionality

Plausible graduation paths: a general L9 semantic-enforcement layer reusable across IoC; the
enforcement substrate for Cognitive Governance guardrails (CASA/Security CEs); an OXP
enrichment/enforcement feedback loop; and enterprise reference implementations / Design
Partner use cases.

## Outcome / Exit Condition

Continue while the proxy is the credible enforcement node for the Cognition Fabric. **Pivot**
if L9/OXP boundaries move enforcement elsewhere; **split** if L9 semantic enforcement and
transport-level enforcement warrant separate teams; **succeed** when MAS communication across
IoC is enforced, observable in OXP, and auditable end-to-end; **stop** if enforcement is better
absorbed by another IoC component.

## Team

See [`team.md`](team.md).
