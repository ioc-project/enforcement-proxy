# Roadmap

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-10T08:58:54Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Intent

Working prototype and demo on **2026-12-15**. Accepted ADR 0045 amends ADR 0035: Sidecar
(Kubernetes/Envoy via explicit manifests), an OpenShell supervisor-middleware adapter and AgentBridge
A2A/MCP over HTTP/1.x on OpenShell, with allow/block and audit evidence. SHADi sender authorization
(ADR 0041) is postponed to a later release; OpenShell replaces the supervisor. Scoped automatic injection under ADR 0037
is implemented after PR #347; its production qualification remains outside the December gate.
Full trace export remains deferred; Envoy traceparent composition stays required by ADR 0030.
October's integration profile is an intermediate demo. ADR 0033's CF content-input contract is
still proposed. MAS-Lab remains the KPI venue under ADR 0040. Rafael accepted NOA as the
reference scenario on 2026-10-28 (`58t.1` closed), replacing the historical SRE scenario.
ADR 0041 replaced the relay topology; SHADi production MLS and identity guarantees still need
deployment qualification before its later release.

## Generation Rules

Epic status, dates and assignees come from Beads. Overdue dates are preserved, not silently moved.
Accepted scope comes from charter/ADRs. Proposals do not override it. Parent-child edges group work;
only active `blocks` prerequisites determine the blocker table. The AgentBridge milestone view
also includes its explicitly selected delivery tasks, including the OpenShell epic that carries AgentBridge in December. Use `assignee`, not the record's `owner`.

## Delivery Shape

| Stage | Intended outcome |
|---|---|
| Current foundation | Shared Go/Envoy enforcement, mediation-core audit and local Compose |
| October integration demo | A2A sender authorization and NOA Envoy through real CF with disclosed deterministic CE; release evidence required |
| December prototype | Sidecar (Kubernetes/Envoy via explicit manifests), OpenShell middleware and AgentBridge A2A/MCP over HTTP/1.x on OpenShell, real CE enforcement at their specified coverage; KPIs measured at MAS-Lab (ADR 0040) |
| Planned outside December | Automatic injection after the ADR 0037 phase-zero compatibility gate |
| Later / deferred | SHADi sender authorization and its group/hosted SLIM modes, Cilium, SDK, full tracing and richer dispositions according to Beads |

## Active Epics

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2my` | Cognition Engine integration | blocked | P1 | rafaelsi | 2026-09-11 |
| `9xf` | Kubernetes deployment foundation and later operator | open | P1 | rafaelsi | 2026-10-16 |
| `edg` | Cilium flavor | open | P1 | jdiaconu | 2027-01-29 |
| `fm0` | L9 semantic allow/block qualification through CF | open | P1 | jdiaconu | 2026-12-15 |
| `hck` | Cognition Fabric enforcement integration and release compatibility | open | P1 | rafaelsi | 2026-12-15 |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `58t` | Reference demo — cognition-level guardrails on a MAS | open | P2 | rafaelsi | 2026-12-15 |
| `vpf` | Deployments | open | P2 | rafaelsi | 2026-12-15 |

### AgentBridge delivery milestones

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j.9` | Oct 20 integration-profile demo — qualify the existing A2A/SLIM harness | closed | P1 | copasseron | 2026-10-20 |
| `02j.1` | AgentBridge relay: A2A/SLIMRPC and native MCP/SLIM | closed | P1 | copasseron | 2026-11-27 |
| `02j` | AgentBridge flavor: SHADi sender authorization over direct SLIM | deferred | P1 | copasseron | — |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `qri3.5` | Qualify AgentBridge A2A/MCP over HTTP/1.x on OpenShell with real CF | in_progress | P1 | copasseron | — |

Historical relay acceptance and SHADi integration qualification are distinct from December delivery,
which ADR 0045 moves to AgentBridge on OpenShell. A2A-only evidence does not close MCP acceptance. The reference-demo data path is
tracked in `58t.2`; overall demo scope and M8 remain separate (`58t`, `58t.7`).
The [team collaboration boundaries](team-assignments.md#agentbridge-collaboration-with-the-core-team)
define the implementation lead, AGNTCY technical relationship, shared-core/security review and
API/audit review. Current capacity is focused on OpenShell and explicit manifests; SHADi A2A is done
and its MCP support is in progress with the maintainers for a later release, and operator automation is planned
outside the December gate. OpenShell replaces the proxy-owned supervisor under ADR 0045.

## Planned (Unscheduled)

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j` | AgentBridge flavor: SHADi sender authorization over direct SLIM | deferred | P1 | copasseron | — |
| `15c` | Trace correlation — traceparent propagation | deferred | P2 | rafaelsi | — |
| `3dz` | CF trace ingestion — the Tracing contract (ioc.cf.tracing.v1) | deferred | P2 | rafaelsi | — |
| `ifh` | Interceptor SDK data path | open | P3 | rafaelsi | — |

## Critical Path

The published CF activity trace/span contract supports current adapters. Rafael confirmed
pre-decision evidence and exact call/session binding as proven on 2026-10-28 (`2my.4`, `3aam` closed).
Timeout configuration and NOA measurements were confirmed complete by Rafael on 2026-10-28 (`2my.6`).
Remaining production semantic/release qualification and identity agreements stay open.
M8 tracks a MAS-Lab run, protocol KPI item sets/reporting, the supported CFN/production CE
combination and both release deployment profiles. Explicit manifests (`9xf.3`) have controlled
fixture qualification; that does not establish production CE or release qualification. OpenShell
middleware needs a pinned revision, identity binding and real CF qualification; SHADi identity/MLS
and experimental MCP dependency limits follow its later release. CFN audit forwarding consumes the published CF-owned generated API with committed receipts and
local journal-to-CFN/PostgreSQL qualification (`hck.2`, `hck.3`). Destination selection alone does
not prove storage; production transport/release qualification remains separate. Production has no proxy-owned UI/database; those
are local debug tools, and the matching release profile remains `vpf.2`. This is separate from
deferred tracing. Automatic
injection does not gate December. Full tracing remains deferred, not a December prerequisite.
PR #347 merged on 2026-10-28: scoped operator adoption, NOA Minikube parity and optional
Envoy boundary publication now exist on main. Bounded local qualification does not close
production outbound identity, secure-journal or CFN/CE release gates.
Inspect [actions](actions.md) for actual issue prerequisites.

## Completed / Retired Epics

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `06w` | Request logging and best-effort audit | closed | P1 | rafaelsi | 2026-10-30 |
| `4cp` | Docs & charter realignment to the GATS architecture | closed | P1 | — | 2026-07-31 |
| `df5` | [epic] Container supervisor flavor | closed | P1 | copasseron | — |
| `lqyw` | Implement ADR 0044 automatic adapter reconciliation | closed | P1 | Rafael Silva (rafaelsi) | — |
| `qmp` | Enforcement proxy core | closed | P1 | rafaelsi | 2026-11-13 |
| `3sm` | Explorer UI for local proxy debugging | closed | P2 | rafaelsi | 2026-12-15 |
| `j3c` | Interceptor SDK implementation work (recovered parent) | closed | P2 | — | — |

## How To Regenerate

Synchronize the working copy from main, safely export intentional Beads updates, then run `python3 scripts/docs/generate_docs.py` and `make docs-beads-check`.
