# Open Questions (under discussion)

These topics are **not yet decided**. Each is tracked as a Beads issue labeled `discussion`
so it surfaces in the roadmap as unresolved. When one is settled, it becomes a numbered ADR
in this folder. List them with `bd list --label=discussion`.

| Topic | What is open | Beads ID |
|-------|--------------|----------|
| Tracing capability of the proxy | How far proxy-native tracing goes beyond preserving/correlating `traceparent`, vs. relying on correlation-only signals (eBPF/Wasm) and an external stack. | `ioc-scaling-enforcement-proxy-65f` |
| Integration & fit with the Cognition Fabric | Boundaries, contracts, and responsibilities between the enforcement proxy and the Cognition Fabric. | `ioc-scaling-enforcement-proxy-9t6` |
| Integration & fit with OXP (Observability Stack) | What telemetry/traces/records flow to OXP, in what format, and where the boundary sits. Related to the proxy tracing-capability question. | `ioc-scaling-enforcement-proxy-ds5` |
| Use cases / demos of integration | Which end-to-end integration use cases and demos to build within the larger multi-component area (Cognition Fabric, OXP, MAS workloads). | `ioc-scaling-enforcement-proxy-are` |

IDs were current at creation time; treat `bd` as authoritative.
