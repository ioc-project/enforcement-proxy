# Team Assignment

<!-- kind: stable · source of truth: org roster; project responsibilities mirrored here -->

T3: Enforcement Proxy. Area: Cognition Fabric for Scaling. BHAG: Internet of Cognition.
Project responsibility is distinct from functional reporting. Live issue assignees come from Beads.

## Roster

| Person | Role | Project responsibilities |
|---|---|---|
| Jean Diaconu (`jdiaconu`) | Lead | Global architecture, charter, shared Go core, Envoy adapter, Cilium flavor, L9 semantic enforcement and L9 relationship, CF alignment, AgentBridge architecture/MLS security review and AGNTCY escalation |
| Corentin Passeron (`copasseron`) | Engineering | AgentBridge implementation and qualification, AGNTCY SLIM/SHADI core-team technical relationship; explicit Kubernetes manifests and packaging; deferred supervisor; operator/injection qualification outside December |
| Rafael Silva (`rafaelsi`) | Engineering | API specifications with Jean, audit/evidence, UI, tracing and SDK targets |

## Leadership & Decision Responsibility

Jean owns project architecture, ADR adoption, the Cilium flavor and L9-facing semantics/relationship. Rafael owns contract specifications jointly with
Jean; CF owns its published API, so proposed cross-team changes require CF agreement. Corentin owns
AgentBridge implementation and deployment/injection design. Jean retains
the MLS/security decision (`02j.4`), overall demo scope and M8; Corentin owns `02j.9` and `58t.2`. Area leads confirm KPI and delivery changes.
An accepted ADR does not close implementation or external-validation tasks by itself.

**Current ownership — 2026-10-28 reconciliation of the 2026-09-17 assignment:** Corentin owns AgentBridge sender-host delivery under ADR 0041 and the later group/hosted
modes and optional containment (`02j.2`, `02j.7`, `02j.8`) under their existing scope and dates.
These are modes of the AgentBridge flavor, not additional flavors. Supervisor remains deferred. Scoped operator implementation landed in PR #347 on 2026-10-28;
remaining identity and secure-journal qualification follows ADR 0037 outside the December gate.
Explicit manifests and production packaging retain their separate release qualification. Cilium (`edg`, `edg.1`, `gxf`) and L9 semantic enforcement
(`fm0`, `ses`), including the L9 relationship, now belong to Jean (`jdiaconu`). Beads `assignee` is authoritative for individual work;
closed decisions retain historical assignees. Capacity conflicts go to Jean for explicit sequencing.

Jean defines L9 semantic requirements; Corentin implements their AgentBridge transport mapping,
and Rafael owns the corresponding API/audit fields. Review changes across these boundaries jointly.

### AgentBridge collaboration with the core team

| Counterpart | Corentin owns | Joint handoff / decision boundary |
|---|---|---|
| **Jean — architecture and shared core** | Adapter design, SLIM lifecycle, implementation, transport tests and deployment evidence | Agree the adapter/core interface; reuse the Go mediation core. Jean reviews changes to common decision, failure and lifecycle behavior and leads the MLS/security decision. Raise scope, capacity and upstream blockers to Jean before changing commitments. |
| **Rafael — CF contracts and audit** | Transport addressing/identity requirements, adapter-to-contract mapping and integration fixtures | Rafael owns API/schema and audit interfaces; jointly verify disposition mapping, identity binding and final evidence. CF contract changes remain agreements with CF, coordinated by Jean and Rafael. |
| **AGNTCY SLIM/SHADI core team** | Day-to-day technical relationship for P9/P10/P11: identify maintainers, clarify supported bindings and versions, steering/subscription ACLs, MLS behavior and hosted extension points | Record named contacts, upstream issues, compatibility results and commitments in Beads (`8gt`, `t5u` and implementation children). Coordinate integration fixes and upstream contributions; Jean supports architectural or roadmap escalation. Assignment does not mean engagement or upstream support is already confirmed. |

Corentin supplies versioned allow/block and CF-failure evidence, explicit denial semantics and
independent upstream-invocation checks. Jean and Rafael review the shared-core and contract/evidence
parts respectively. Implementation ownership includes release qualification; a compiling adapter
alone does not establish interoperability or security.

## Advisors

No named advisors are recorded in this repository.

## External / Partner Engagement Owners

| Relationship | Owner | Recorded state |
|---|---|---|
| CF contract and runtime | Jean/Rafael | Published API consumed; evidence and configurable timeout/NOA measurements confirmed complete; audit persistence and proposed response enrichment remain open |
| AGNTCY SLIM/SHADI | Corentin; Jean as architecture sponsor | Engagement/validation tracked by `-8gt`; do not infer external confirmation from local investigation |
| Design partner / demo venue | Jean | ADR 0040: MAS-Lab venue and NOA owners as internal design partner, both reported 2026-10-08; named counterparts not yet recorded |

## Peer T3s in the Area

| Peer | Boundary |
|---|---|
| CF | Fabric contracts, CE orchestration and context |
| L9 | Message and interaction semantics; Jean is counterpart |
| CASA / Detective Investigations | Target enforcement consumers through CF |
| Security Detections | Analytics relationship |
| OXP | Area peer, no direct proxy contract |
| MAS-Lab | KPI validation venue (ADR 0040); Mycelium has no December role |

See [dependencies](dependencies.md) for project edges, and generated [actions](actions.md) for
current work. Superseded responsibilities remain in git/ADR history rather than competing prose.
