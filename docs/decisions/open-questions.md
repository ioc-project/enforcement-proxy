# Open Questions (under discussion)

These topics are **not yet decided**. Each is tracked as a Beads issue labeled `discussion`
so it surfaces in the roadmap as unresolved. When one is settled, it becomes a numbered ADR
in this folder. List them with `bd list --label=discussion`.

The strategic direction — the proxy is the **Enforcement node of the IoC Cognition Fabric**,
with **L9** and **OXP** at the core — is now decided (see
[0005](0005-enforcement-node-of-the-ioc-cognition-fabric.md)) and lives in the epics. What
remains open below is scoped beneath those epics.

| Topic | What is open | Beads ID |
|-------|--------------|----------|
| Use cases / demos of integration | Which end-to-end demos to build (tied to Design Partner use cases / enterprise ref impls) to prove the T3's KPIs. | `ioc-scaling-enforcement-proxy-are` |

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
