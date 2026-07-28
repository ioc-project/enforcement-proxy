# Roadmap

The roadmap is **backed by Beads (`bd`)**, not by this file. The local Dolt database is the
source of truth; `.beads/issues.jsonl` is only a passive export. This document is the
human-readable narrative — always confirm current status with `bd`.

## IoC alignment

This T3 (Enforcement Proxy) builds the **Enforcement** node of the **Cognition Fabric for
Scaling** Area, under the **IoC BHAG**. We **share the Area** with the **CF** T3 (the Cognition
Fabric itself) and the **OXP** T3, so both the Cognition Fabric and OXP are part of our flow,
not downstream consumers. The IoC core is the **L9 protocol** (semantic alignment/coordination)
working with **OXP** (cognitive observability & enrichment); the proxy reads the fabric's shared
context and enforces alignment and governance on MAS communication via **Cognition Engine**
guardrails. The roadmap below sequences the work to get there. See [`charter.md`](charter.md).

## How to read the roadmap

```bash
bd prime                 # load workflow context (run after a new session/compaction)
bd ready                 # issues ready to work (no blockers)
bd list --status=open    # everything still open
bd show <id>             # full detail for one epic/issue
bd stats                 # open/closed/blocked counts
bd list --label=discussion   # open questions still under discussion
```

IDs below were current at creation time and may change as work progresses — treat `bd` as
authoritative.

## Epics

| Priority | Epic | Role in IoC | Beads ID |
|----------|------|-------------|----------|
| P1 | Enforcement proxy core | L7 Envoy as the sole allow/block point (local `403`) — the enforcement substrate. | `ioc-scaling-enforcement-proxy-qmp` |
| P1 | Request logging & audit | Auditable evidence per request; a primary OXP signal source. | `ioc-scaling-enforcement-proxy-06w` |
| P1 | Trace correlation — traceparent propagation | Cognitive-observability foundation across the four MAS paths; feeds OXP + L9. | `ioc-scaling-enforcement-proxy-15c` |
| P1 | **L9 semantic enforcement** | IoC core: enforce L9-derived alignment/governance, beyond message-level allow/block. | `ioc-scaling-enforcement-proxy-fm0` |
| P1 | **OXP integration — cognitive observability & enrichment** | IoC core partner: emit signals to OXP, consume enrichment to inform enforcement. | `ioc-scaling-enforcement-proxy-3dz` |
| P1 | **Cognition Fabric integration (Enforcement node)** | Shared-area core: read the fabric's shared context (Cognition Store, COGS CE, interaction plane) and apply fabric-governed decisions. | `ioc-scaling-enforcement-proxy-hck` |
| P2 | Cognition Engine integration | Cognitive Governance: CASA/Security CE guardrails over `ioc.ce.v1`. | `ioc-scaling-enforcement-proxy-2my` |
| P2 | Control plane / operator | MAS discovery, sidecar injection, aggregator API. | `ioc-scaling-enforcement-proxy-9xf` |
| P2 | Explorer UI (frontend) | Browse records and follow traces across hops. | `ioc-scaling-enforcement-proxy-3sm` |
| P2 | Deployments | Helm/Docker/minikube for proxy, operator, propagator, UI. | `ioc-scaling-enforcement-proxy-vpf` |

The **P1** epics establish enforcement, auditability, and cognitive observability with the IoC
core — **L9**, **OXP**, and the **Cognition Fabric** (our shared-area partner) — wired into the
flow. The **P2** epics mature Cognition Engine guardrails and scale the proxy (control plane,
UI, deployments).

## Open questions (under discussion)

Tracked as Beads issues labeled `discussion` — see
[`decisions/open-questions.md`](decisions/open-questions.md). The strategic direction (L9 and
OXP as the IoC core the proxy builds on) is set and now lives in the epics above; what remains
open:

- **Use cases / demos of integration** (`ioc-scaling-enforcement-proxy-are`) — which
  end-to-end demos to build (tied to Design Partner use cases / enterprise ref impls) to prove
  the T3's KPIs.

Earlier open questions on OXP fit, proxy tracing capability, and Cognition Fabric fit have been
**promoted into epics** (OXP integration, L9 semantic enforcement / OXP, Cognition Fabric
integration) — their `bd` issues are superseded and closed.

## Not yet a near-term epic

The `sdk/` component exists as a folder but has no dedicated epic yet; SDK stubs are generated
from `backend/api` and will be scheduled alongside the API contract work.
