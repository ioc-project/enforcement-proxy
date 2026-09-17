# Team Assignment

<!-- kind: stable · source of truth: org roster; project responsibilities mirrored here -->

T3: Enforcement Proxy. Area: Cognition Fabric for Scaling. BHAG: Internet of Cognition.
Project responsibility is distinct from functional reporting. Live issue assignees come from Beads.

## Roster

| Person | Role | Project responsibilities |
|---|---|---|
| Jean Diaconu (`jdiaconu`) | Lead | Global architecture, charter, shared core, Envoy and AgentBridge adapters, CF alignment, AGNTCY relationship |
| Corentin Passeron (`copasseron`) | Engineering | Supervisor/Cilium targets, Kubernetes operator/injection, packaging, L9 semantics and relationship |
| Rafael Silva (`rafaelsi`) | Engineering | API specifications with Jean, audit/evidence, UI, tracing and SDK targets |

## Leadership & Decision Responsibility

Jean owns project architecture and ADR adoption. Rafael owns contract specifications jointly with
Jean; CF owns its published API, so proposed cross-team changes require CF agreement. Corentin owns
L9-facing semantics and deployment/injection design. Area leads confirm KPI and delivery changes.
An accepted ADR does not close implementation or external-validation tasks by itself.

## Advisors

No named advisors are recorded in this repository.

## External / Partner Engagement Owners

| Relationship | Owner | Recorded state |
|---|---|---|
| CF contract and runtime | Jean/Rafael | Published API consumed; content/item/deadline agreement still open |
| AGNTCY SLIM/SHADI | Jean | Engagement/validation tracked by `-8gt`; do not infer external confirmation from local investigation |
| Design partner / demo venue | Jean | Named partner and venue remain unresolved (`-are`, `-40p`) |

## Peer T3s in the Area

| Peer | Boundary |
|---|---|
| CF | Fabric contracts, CE orchestration and context |
| L9 | Message and interaction semantics; Corentin is counterpart |
| CASA / Detective Investigations | Target enforcement consumers through CF |
| Security Detections | Analytics relationship |
| OXP | Area peer, no direct proxy contract |
| MAS-Lab / Mycelium | Candidate validation environments |

See [dependencies](dependencies.md) for project edges, and generated [actions](actions.md) for
current work. Superseded responsibilities remain in git/ADR history rather than competing prose.
