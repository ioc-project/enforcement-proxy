# Roadmap

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-17T08:28:32Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Intent

Working prototype and demo on **2026-12-15**. The accepted scope remains AgentBridge relay,
Kubernetes/Envoy and supervisor, allow/block and audit evidence. Full trace export is deferred;
Envoy traceparent composition remains required by ADR 0030. ADR 0035 proposes, but does not adopt,
a narrower delivery sequence. October's integration profile is an intermediate demo.

## Generation Rules

Epic status, dates and assignees come from Beads. Overdue dates are preserved, not silently moved.
Accepted scope comes from charter/ADRs. Proposals do not override it. Parent-child edges group work;
only active `blocks` prerequisites determine the blocker table.

## Delivery Shape

| Stage | Intended outcome |
|---|---|
| Current foundation | Shared Go/Envoy enforcement, controller audit and local Compose |
| October integration demo | A2A/SLIM relay through real CF with disclosed deterministic CE; release evidence required |
| December prototype | Three accepted flavors and real CE enforcement at their specified coverage; KPI/venue proof |
| Later / deferred | Group/hosted SLIM, Cilium, SDK, full tracing and richer dispositions according to Beads |

## Active Epics

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j` | AgentBridge flavor (SLIM mediation endpoint) | open | P1 | jdiaconu | 2026-12-15 |
| `06w` | Request logging and best-effort audit | open | P1 | rafaelsi | 2026-10-30 |
| `2my` | Cognition Engine integration | open | P1 | jdiaconu | 2026-09-11 |
| `9xf` | Control plane / operator | open | P1 | copasseron | 2026-10-16 |
| `df5` | [epic] Container supervisor flavor | open | P1 | copasseron | 2026-11-27 |
| `edg` | Cilium flavor | open | P1 | copasseron | 2027-01-29 |
| `fm0` | L9 semantic enforcement | open | P1 | copasseron | 2026-12-15 |
| `hck` | Cognition Fabric integration (Enforcement node) | open | P1 | jdiaconu | 2026-12-15 |
| `qmp` | Enforcement proxy core | open | P1 | jdiaconu | 2026-11-13 |
| `3sm` | Explorer UI (frontend) | open | P2 | rafaelsi | 2026-12-15 |
| `58t` | Reference demo — cognition-level guardrails on a MAS | open | P2 | jdiaconu | 2026-12-15 |
| `vpf` | Deployments | open | P2 | copasseron | 2026-12-15 |

## Planned (Unscheduled)

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `15c` | Trace correlation — traceparent propagation | deferred | P2 | rafaelsi | — |
| `3dz` | CF trace ingestion — the Tracing contract (ioc.cf.tracing.v1) | deferred | P2 | rafaelsi | — |
| `j3c` | Interceptor SDK implementation work (recovered parent) | open | P2 | — | — |
| `ifh` | Interceptor SDK data path | open | P3 | rafaelsi | — |

## Critical Path

Adapter integration can use the published CF contract. Semantic enforcement still depends on exact
item/content delivery, identity and deadline agreement with CF. MLS review gates production SLIM
claims; supervisor interception/block semantics and Kubernetes injection need their own evidence.
Full tracing is not a December blocker. Inspect [actions](actions.md) for actual issue prerequisites.

## Completed / Retired Epics

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `4cp` | Docs & charter realignment to the GATS architecture | closed | P1 | — | 2026-07-31 |

## How To Regenerate

Safely export reconciled Dolt state, then run `python3 scripts/generate_docs.py` and `make docs-beads-check`.
