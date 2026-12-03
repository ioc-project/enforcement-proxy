# Team Assignment

<!-- kind: stable · source of truth: org roster; project responsibilities mirrored here -->

Project responsibility is distinct from functional reporting. Live issue assignees come from Beads.

## Roster

| Person | Role | Project responsibilities |
|---|---|---|
| Jean Diaconu (`jdiaconu`) | Lead | Global architecture, charter, shared-core/Envoy architecture review, Cilium flavor, L9 semantic enforcement and L9 relationship, CF alignment and AgentBridge-on-OpenShell architecture/security review |
| Corentin Passeron (`copasseron`) | Engineering | December OpenShell adapter and AgentBridge-on-OpenShell delivery and qualification, NVIDIA OpenShell technical relationship |
| Rafael Silva (`rafaelsi`; GitHub `rafaelsilva29`) | Engineering | Shared Go core and Envoy implementation, Kubernetes/operator and packaging integration, CF/CE integration and API specifications with Jean, audit/evidence, CI, NOA demo integration and walkthrough; existing tracing and SDK targets |

## Leadership & Decision Responsibility

Jean owns project architecture, ADR adoption, the Cilium flavor and L9-facing semantics/relationship. Rafael owns contract specifications jointly with
Jean; CF owns its published API, so proposed cross-team changes require CF agreement. Corentin owns
OpenShell adapter and AgentBridge-on-OpenShell transport/deployment design. Rafael owns Kubernetes/operator implementation and qualification. Jean retains
security decisions, overall demo scope and M8; Beads retains individual task assignments. The maintainers confirm KPI and delivery changes.
An accepted ADR does not close implementation or external-validation tasks by itself.

**OSS scope update - 2026-12-03 ([ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md)):**
Envoy and OpenShell are the two supported adapters. Corentin owns OpenShell middleware,
AgentBridge on OpenShell and the OpenShell relationship; Rafael retains shared-core,
Envoy, API/audit and Kubernetes/operator responsibilities. Jean retains architecture and
security review, Cilium and L9 semantics/relationship. Retired SHADi/SLIM and hosted-mode
assignments are historical, not ongoing delivery commitments. Beads assignees remain
authoritative; retirement task updates are handled by the task owner.

**Delivery attribution — 2026-10-28:** At Rafael's request, GitHub assignments include both open work and closed delivery issues backed by his merged PRs and Codex sessions. This corrects the earlier implementation assignments for the shared Go/Envoy core, Kubernetes/operator, CF integration, CI and NOA walkthrough. Examples include PRs #297/#300 (core), #305/#267 (CI), #320/#347 (Kubernetes), #322/#334/#345 (Explorer/audit), #326/#340/#341 (CF/demo integration) and #359 (workflow logs). At that date SLIM/SHADi belonged to Corentin, as Rafael confirmed; ADR 0051 subsequently retired that scope. Jean retains architecture, external relationships, KPI agreement and MAS-Lab coordination. An assignee identifies delivery responsibility; it does not change issue status, establish production qualification or rewrite authorship.

Jean defines L9 semantic requirements; Corentin implements their OpenShell adapter mapping,
and Rafael owns the corresponding API/audit fields. Review changes across these boundaries jointly.

### AgentBridge collaboration with the core team

| Counterpart | Corentin owns | Joint handoff / decision boundary |
|---|---|---|
| **Jean — architecture and shared core** | Adapter design, OpenShell lifecycle, implementation, transport tests and deployment evidence | Agree the adapter/core interface; reuse the Go mediation core. Jean reviews changes to common decision, failure and lifecycle behavior and leads security decisions. Raise scope, capacity and upstream blockers to Jean before changing commitments. |
| **Rafael — CF contracts and audit** | Transport addressing/identity requirements, adapter-to-contract mapping and integration fixtures | Rafael owns API/schema and audit interfaces; jointly verify disposition mapping, identity binding and final evidence. CF contract changes remain agreements with CF, coordinated by Jean and Rafael. |
| **NVIDIA OpenShell maintainers** | Day-to-day technical relationship for P12: supported supervisor-middleware revision or release, phase-2 transport authentication and the identity context available to middleware | Record contacts, upstream issues and compatibility results in Beads (OpenShell epic and risk). Jean supports escalation. Assignment does not mean engagement is confirmed. |

Corentin supplies versioned allow/block and CF-failure evidence, explicit denial semantics and
independent upstream-invocation checks. Jean and Rafael review the shared-core and contract/evidence
parts respectively. Implementation ownership includes release qualification; a compiling adapter
alone does not establish interoperability or security.

## Advisors

No named advisors are recorded in this repository.

## External / Partner Engagement Owners

| Relationship | Owner | Recorded state |
|---|---|---|
| CF contract and runtime | Jean/Rafael | Published enforcement and CFN audit APIs consumed by Envoy and OpenShell; named local delivery/readback evidence exists. Production CFN/CE compatibility, release-profile audit qualification and proposed response enrichment remain open (`hck.1`, `hck.2`, `2my.1`) |
| NVIDIA OpenShell | Corentin; Jean as architecture sponsor | ADR 0045 dependency for the December OpenShell and AgentBridge deliverables; no engagement recorded |
| Design partner / demo venue | Jean | ADR 0040: MAS-Lab venue and NOA owners as internal design partner, both reported 2026-10-08; named counterparts not yet recorded |

## Related IoC projects

| Project | Boundary |
|---|---|
| CF | Fabric contracts, CE orchestration and context |
| L9 | Message and interaction semantics; Jean is counterpart |
| CASA / Detective Investigations | Target enforcement consumers through CF |
| Security Detections | Analytics relationship |
| OXP | IoC peer, no direct proxy contract |
| MAS-Lab | KPI validation venue (ADR 0040); Mycelium has no December role |

See [dependencies](dependencies.md) for project edges, and generated [actions](actions.md) for
current work. Superseded responsibilities remain in git/ADR history rather than competing prose.
