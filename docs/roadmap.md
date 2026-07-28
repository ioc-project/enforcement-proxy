# Roadmap

The roadmap is **backed by Beads (`bd`)**, not by this file. The local Dolt database is the
source of truth; `.beads/issues.jsonl` is only a passive export. This document is the
human-readable narrative — always confirm current status with `bd`.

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

| Priority | Epic | Beads ID |
|----------|------|----------|
| P1 | Enforcement proxy core — L7 Envoy filter as the sole allow/block point (local `403`). | `ioc-scaling-enforcement-proxy-qmp` |
| P1 | Request logging & audit — structured record per intercepted request. | `ioc-scaling-enforcement-proxy-06w` |
| P1 | Trace correlation — W3C `traceparent` propagation across the four MAS paths. | `ioc-scaling-enforcement-proxy-15c` |
| P2 | Control plane / operator — MAS discovery, sidecar injection, aggregator API. | `ioc-scaling-enforcement-proxy-9xf` |
| P2 | Cognition Engine integration — `ioc.ce.v1` gRPC policy extension point. | `ioc-scaling-enforcement-proxy-2my` |
| P2 | Explorer UI (frontend) — browse records and follow traces across hops. | `ioc-scaling-enforcement-proxy-3sm` |
| P2 | Deployments — Helm/Docker/minikube for proxy, operator, propagator, UI. | `ioc-scaling-enforcement-proxy-vpf` |

The P1 epics deliver the initial release described in the [charter](charter.md): a visible
allow/block decision, an auditable request log, and end-to-end trace correlation. The P2
epics add the control plane, policy, UI, and deployment tooling.

## Open questions (under discussion)

Tracked as Beads issues labeled `discussion` — see
[`decisions/open-questions.md`](decisions/open-questions.md). These are not yet decided:
proxy tracing capability, fit with the Cognition Fabric, fit with OXP (observability stack),
and integration use cases/demos.

## Not yet a near-term epic

The `sdk/` component exists as a folder but has no dedicated epic yet; SDK stubs are
generated from `backend/api` and will be scheduled alongside the API contract work.
