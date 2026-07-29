# Discussions

<!-- kind: dynamic · source of truth: GitHub (this file) + Beads issues labeled `discussion` -->

Topics that are **open** — under discussion, not yet decided. Each is tracked as a Beads issue so
it surfaces in the roadmap as unresolved. When one settles, it becomes a numbered ADR in
[`decisions/`](decisions/README.md) and its Beads issue is closed.

Decided direction lives in the ADRs; the combined pending-and-decided view is
[`decision-log.md`](decision-log.md). Settled: the proxy mediates L9 conversations and tool
calling and applies a `Disposition` obtained through the Enforcing Cognition Fabric APIs
([0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)), it is the Enforcement
node of the fabric ([0005](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md)), and
it ships in four deployment flavors ([0007](decisions/0007-deployment-flavors.md)) across two
operating models ([0008](decisions/0008-white-box-and-black-box-operating-models.md)).

## Open topics

| # | Topic | What is open | Owner | Beads ID |
|---|-------|--------------|-------|----------|
| 1 | **Enforcing CF API contract shape** | The submitted-item and `Disposition` message shapes are unspecified. Does `modify` return a replacement item or a patch? Can `inject` add messages attributed to the fabric rather than an agent? Is the call synchronous on the request path, and what is the fail-open/fail-closed default? This gates the proxy core, every CE integration, and the SDK path. | Jean | `ioc-scaling-enforcement-proxy-2my` |
| 2 | **Cognition Engine guardrail prioritization** | Which guardrail CEs the proxy serves first — CASA, Security Detections, or Detective Investigations — and whether the proxy mediates only guardrail CEs or also accelerator CEs. Includes the CASA SLM relationship. | Jean | `ioc-scaling-enforcement-proxy-pon` |
| 3 | **Consuming fabric collective context for enforcement** | How the proxy consumes the fabric's shared context — knowledge graphs, memories, beliefs, the Cognition Store — to enrich what it submits. What is read versus written, and whether the Cognition Store is part of OXP or distinct (the architecture says "potentially part of OXP"). | Jean | `ioc-scaling-enforcement-proxy-ezb` |
| 4 | **Real-time detection of cognitive challenges** | Which cognitive challenges — misalignment, drift, deadlock, degraded coordination — the proxy detects in real time from OXP trajectories, versus which it merely forwards for a CE to detect, and how detection drives a disposition. | Jean | `ioc-scaling-enforcement-proxy-7zk` |
| 5 | **Cross-vendor / cross-org enforcement & trust boundaries** | Enforcing across vendor and organizational trust boundaries; transparent mediation when agents cannot be modified; non-bypassability in gray-box MAS. Directly bounds the black-box operating model's guarantees. | Corentin | `ioc-scaling-enforcement-proxy-4fo` |
| 6 | **Use cases / demos of integration** | Which end-to-end demos to build — tied to Design Partner use cases and enterprise reference implementations — to prove the charter's KPIs. The T3's largest evidence gap. | Jean | `ioc-scaling-enforcement-proxy-are` |
| 7 | **Validation environments: Mycelium playground & MAS-Lab** | Whether Mycelium is the target playground for exercising the proxy end-to-end, and what role MAS-Lab plays in validating enforcement against representative MAS. Feeds topic 6. | Rafa | `ioc-scaling-enforcement-proxy-40p` |
| 8 | **Cilium flavor scope and boundary with the Envoy filter** | Whether the Cilium flavor shares a mediation abstraction with the sidecar + Envoy path or is an independent implementation, and whether Cilium can mediate L7 L9 messages or only propagate traces. Drawing this boundary late risks two implementations of the same logic. | Corentin | Cilium flavor epic |
| 9 | **Confirm charter KPI targets & OXP/OXB naming** | Area-lead confirmation of the KPI target values marked `_(confirm)_` in [`charter.md`](charter.md) — notably the added-latency budget — plus whether "OXB" as used by the team is the same component as "OXP". | Jean | `ioc-scaling-enforcement-proxy-j5d` |

## Resolved into decisions

Topics whose direction is now settled. Their `discussion` issues were superseded and closed;
remaining "how" detail is tracked inside the owning epic.

| Former topic | Resolved as | Successor |
|---|---|---|
| SDK-based enforcement as an alternative to the eBPF+Envoy data path | The interceptor SDK is a **supported dev/test data path and adoption accelerator**, not a replacement for the Kubernetes flavors — [ADR 0007](decisions/0007-deployment-flavors.md) | Interceptor SDK data path epic (supersedes `-fse` and hackathon epic `-j3c`) |
| Tracing capability of the proxy | The proxy propagates traces to OXP itself in the black-box model — [ADR 0002](decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md), [ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md) | `ioc-scaling-enforcement-proxy-3dz` |
| Integration & fit with OXP | OXP is a signal source and sink inside our flow, not a downstream consumer | `ioc-scaling-enforcement-proxy-3dz` |
| Integration & fit with the Cognition Fabric | The proxy is the fabric's Enforcement node and consumes its signals — [ADR 0005](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md) | `ioc-scaling-enforcement-proxy-hck` |

## How to work these

```bash
bd list --label=discussion    # open topics
bd show <id>                  # full detail for one
```

When a topic settles: write the ADR in [`decisions/`](decisions/README.md), add it to
[`decision-log.md`](decision-log.md), move the row here into *Resolved into decisions*, and close
the Beads issue with a `supersedes` dependency on the epic that carries the remaining work.
