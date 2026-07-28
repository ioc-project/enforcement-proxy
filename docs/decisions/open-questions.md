# Open Questions (under discussion)

These topics are **not yet decided**. Each is tracked as a Beads issue labeled `discussion`
so it surfaces in the roadmap as unresolved. When one is settled, it becomes a numbered ADR
in this folder. List them with `bd list --label=discussion`.

The strategic direction — the proxy is the **Enforcement node of the IoC Cognition Fabric**,
with **L9** and **OXP** at the core — is now decided (see
[0005](0005-enforcement-node-of-the-ioc-cognition-fabric.md)) and lives in the epics. What
remains open below is scoped beneath those epics.

| Topic | What is open | Slide | Beads ID |
|-------|--------------|-------|----------|
| Use cases / demos of integration | Which end-to-end demos to build (tied to Design Partner use cases / enterprise ref impls) to prove the T3's KPIs. | 4, 8 | `ioc-scaling-enforcement-proxy-are` |
| Real-time detection of cognitive challenges | Which cognitive challenges (misalignment, drift, deadlock, degraded coordination) the proxy detects in real time, and how detection drives an enforcement/alignment action. | 5 | `ioc-scaling-enforcement-proxy-7zk` |
| Consuming fabric collective context for enforcement | How the proxy consumes the fabric's shared context (knowledge graphs, memories, beliefs, Cognition Store) to inform decisions — read vs. write. | 6 | `ioc-scaling-enforcement-proxy-ezb` |
| Cognition Engine guardrail prioritization | Which guardrail CEs to integrate first (CASA / Security Detections / Security Investigations), accelerator vs guardrail scope, and the CASA SLM relationship. | 7 | `ioc-scaling-enforcement-proxy-pon` |
| Validation environments: Mycelium playground & MAS-Lab | Whether Mycelium is the target playground for the proxy end-to-end, and MAS-Lab's role in validating enforcement. | 4, 8, 9 | `ioc-scaling-enforcement-proxy-40p` |
| Cross-vendor / cross-org enforcement & trust boundaries | Enforcing across vendor/org trust boundaries, transparent interception when agents can't be modified, non-bypassability in gray-box MAS. | 4 | `ioc-scaling-enforcement-proxy-4fo` |
| Confirm charter DRAFT items & OXP/OXB naming (P2) | Market Making vs Serving, KPI targets/timeframes, and OXP/OXB naming — to settle with Area leads. | 24, 25 | `ioc-scaling-enforcement-proxy-j5d` |

## Promoted to epics (resolved direction, details tracked in the epic)

Earlier open questions are now committed objectives; their `discussion` issues were superseded
and closed:

- **Proxy tracing capability** and **OXP fit** → epic **OXP integration — cognitive
  observability & enrichment** (`ioc-scaling-enforcement-proxy-3dz`). The remaining "how"
  (signal formats, boundary with OXP) is tracked inside that epic.
- **Cognition Fabric fit** → epic **Cognition Fabric integration (Enforcement node)**
  (`ioc-scaling-enforcement-proxy-hck`).
- **L9** semantic alignment enforcement → epic **L9 semantic enforcement**
  (`ioc-scaling-enforcement-proxy-fm0`).

IDs were current at creation time; treat `bd` as authoritative.
