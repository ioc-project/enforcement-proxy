# Roadmap

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-14T14:15:52Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Intent

Working prototype and demo on **2026-12-15**. Accepted ADR 0045 amends ADR 0035: Sidecar
(Kubernetes/Envoy via explicit manifests), an OpenShell supervisor-middleware adapter and AgentBridge
A2A/MCP over HTTP/1.x on OpenShell, with allow/block and audit evidence.
[ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its native MCP/SLIM
integration from OSS. Envoy and OpenShell are the only supported adapters; removed selections
fail explicitly without fallback. OpenShell replaces the proxy-owned supervisor. Scoped automatic injection under ADR 0037
is implemented after PR #347; its production qualification remains outside the December gate.
Full trace export remains deferred; Envoy traceparent composition stays required by ADR 0030.
[ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) retires the opt-in
Envoy boundary publisher; application-owned telemetry supplies evidence, and the retired
`activity_profile: boundary` fails explicitly.
October's integration profile is historical evidence, not current adapter support. ADR 0036
supersedes ADR 0033's CF content-input contract. MAS-Lab remains the KPI venue under ADR 0040. Rafael accepted NOA as the
reference scenario on 2026-10-28 (`58t.1` closed), replacing the historical SRE scenario.
ADRs 0039/0041 preserve the retired relay/sender-host rationale and dated evidence; neither
establishes a current SHADi deployment path or future release commitment.

## Generation Rules

Epic status, dates and assignees come from Beads. Overdue dates are preserved, not silently moved.
Accepted scope comes from charter/ADRs. Proposals do not override it. Parent-child edges group work;
only active `blocks` prerequisites determine the blocker table. The AgentBridge milestone view
includes historical delivery records and the OpenShell epic that carries AgentBridge in December.
Historical task rows retain their exported state; they do not override ADR 0051 or restore a
retired flavor. Use `assignee`, not the record's `owner`.

## Delivery Shape

| Stage | Intended outcome |
|---|---|
| Current foundation | Shared Go core, Envoy/OpenShell adapters, direct CFN audit and native installation controllers |
| Historical October integration demo | Then-current A2A sender authorization and NOA Envoy through real CF with disclosed deterministic CE; not current SHADi support or release qualification |
| December prototype | Sidecar (Kubernetes/Envoy via explicit manifests), OpenShell middleware and AgentBridge A2A/MCP over HTTP/1.x on OpenShell, real CE enforcement at their specified coverage; KPIs measured at MAS-Lab (ADR 0040) |
| Implemented outside the December gate | Scoped automatic injection/operator adoption; production qualification remains separate |
| Later / deferred | Cilium, SDK, full tracing and richer dispositions according to Beads; no retained SHADi flavor |

## Active Epics

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2my` | Cognition Engine integration | blocked | P1 | rafaelsi | 2026-09-11 |
| `edg` | Cilium flavor | open | P1 | jdiaconu | 2027-01-29 |
| `fm0` | L9 semantic allow/block qualification through CF | open | P1 | jdiaconu | 2026-12-15 |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `58t` | Reference demo — cognition-level guardrails on a MAS | open | P2 | rafaelsi | 2026-12-15 |

### AgentBridge history and OpenShell milestones

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j.9` | Oct 20 integration-profile demo — qualify the existing A2A/SLIM harness | closed | P1 | copasseron | 2026-10-20 |
| `02j.1` | AgentBridge relay: A2A/SLIMRPC and native MCP/SLIM | closed | P1 | copasseron | 2026-11-27 |
| `02j` | AgentBridge flavor: SHADi sender authorization over direct SLIM | closed | P1 | copasseron | — |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `qri3.5` | Qualify AgentBridge A2A/MCP over HTTP/1.x on OpenShell with real CF | closed | P1 | copasseron | — |

Historical relay acceptance and SHADi integration qualification retain their original scope;
ADR 0051 retires those implementations. December AgentBridge delivery uses OpenShell under
ADR 0045. A2A-only evidence does not close MCP acceptance. The reference-demo data path is
tracked in `58t.2`; overall demo scope and M8 remain separate (`58t`, `58t.7`).
The [team collaboration boundaries](team-assignments.md#agentbridge-collaboration-with-the-core-team)
define the OpenShell implementation lead and upstream relationship, shared-core/security review and
API/audit review. December delivery covers Envoy and OpenShell, including AgentBridge on OpenShell;
AgentBridge is not a third adapter. Scoped operator automation is implemented
outside the December gate. OpenShell replaces the proxy-owned supervisor under ADR 0045.

## Planned (Unscheduled)

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `ifh` | Interceptor SDK data path | open | P3 | rafaelsi | — |
| `n0km` | Qualify onboarding of a selected external MAS (future) | deferred | P3 | — | — |

## Critical Path

The published CF activity trace/span contract supports current adapters. Rafael confirmed
pre-decision evidence and exact call/session binding as proven on 2026-10-28 (`2my.4`, `3aam` closed).
Timeout configuration and NOA measurements were confirmed complete by Rafael on 2026-10-28 (`2my.6`).
Remaining production semantic/release qualification and identity agreements stay open.
M8 tracks a MAS-Lab run, protocol KPI item sets/reporting, the supported CFN/production CE
combination and both release deployment profiles. Explicit manifests (`9xf.3`) have controlled
fixture qualification; that does not establish production CE or release qualification.
The [current architecture](architecture.md#progress-against-architecture) records implemented
OpenShell middleware on pinned v0.1.6, authenticated identity binding, and named real-CF
Docker/Minikube campaigns. CFN audit delivery, including OpenShell variants, is implemented
through committed receipts and bounded volatile queues; ADR 0047 removes the proxy database,
UI, BFF and settings/query APIs. The [audit specification](specs/audit-persistence-settings.md#implementation-and-acceptance)
separates those local results from remaining release-profile audit qualification (`hck.2`),
production CFN/CE compatibility (`hck.1`) and packaging/transport qualification (`vpf.2`).
Retired SHADi/SLIM qualification is not a current delivery dependency. CF-owned published
schemas and stored audit history remain unchanged; their compatibility belongs to CF.
Scoped operator adoption and NOA Minikube parity are
implemented; production outbound identity qualification remains separate. Automatic injection
does not gate December. Full CF tracing remains deferred, not a December prerequisite.
Inspect [actions](actions.md) for actual issue prerequisites.

## Completed / Retired Epics

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j` | AgentBridge flavor: SHADi sender authorization over direct SLIM | closed | P1 | copasseron | — |
| `06w` | Request logging and best-effort audit | closed | P1 | rafaelsi | 2026-10-30 |
| `4cp` | Docs & charter realignment to the GATS architecture | closed | P1 | — | 2026-07-31 |
| `9xf` | Kubernetes deployment foundation and later operator | closed | P1 | rafaelsi | 2026-10-16 |
| `df5` | [epic] Container supervisor flavor | closed | P1 | copasseron | — |
| `hck` | Cognition Fabric base enforcement integration | closed | P1 | rafaelsi | 2026-12-15 |
| `lqyw` | Implement ADR 0044 automatic adapter reconciliation | closed | P1 | Rafael Silva (rafaelsi) | — |
| `qmp` | Enforcement proxy core | closed | P1 | rafaelsi | 2026-11-13 |
| `sm8v` | OSS readiness fixes and native qualification | closed | P1 | copasseron | — |
| `15c` | Trace correlation — traceparent propagation | closed | P2 | rafaelsi | — |
| `3dz` | CF trace ingestion — the Tracing contract (ioc.cf.tracing.v1) | closed | P2 | rafaelsi | — |
| `3sm` | Explorer UI for local proxy debugging | closed | P2 | rafaelsi | 2026-12-15 |
| `j3c` | Interceptor SDK implementation work (recovered parent) | closed | P2 | — | — |
| `vpf` | Deployment foundation for Envoy and OpenShell | closed | P2 | rafaelsi | 2026-12-15 |
| `vg4d` | Qualify generic onboarding with the example MAS | closed | P3 | Rafael Silva (rafaelsi) | — |

## How To Regenerate

Synchronize the working copy from main, safely export intentional Beads updates, then run `python3 scripts/docs/generate_docs.py` and `make docs-beads-check`.
