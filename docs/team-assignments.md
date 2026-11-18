# Team Assignment

<!-- kind: stable · source of truth: org roster; project responsibilities mirrored here -->

T3: Enforcement Proxy. Area: Cognition Fabric for Scaling. BHAG: Internet of Cognition.
Project responsibility is distinct from functional reporting. Live issue assignees come from Beads.

## Roster

| Person | Role | Project responsibilities |
|---|---|---|
| Jean Diaconu (`jdiaconu`) | Lead | Global architecture, charter, shared-core/Envoy architecture review, Cilium flavor, L9 semantic enforcement and L9 relationship, CF alignment, AgentBridge architecture/MLS security review and AGNTCY escalation |
| Corentin Passeron (`copasseron`) | Engineering | December OpenShell adapter and AgentBridge-on-OpenShell delivery and qualification, NVIDIA OpenShell technical relationship, postponed SLIM/SHADi AgentBridge implementation and AGNTCY SLIM/SHADI core-team technical relationship |
| Rafael Silva (`rafaelsi`; GitHub `rafaelsilva29`) | Engineering | Shared Go core and Envoy implementation, Kubernetes/operator and packaging integration, CF/CE integration and API specifications with Jean, audit/evidence, CI, NOA demo integration and walkthrough; existing tracing and SDK targets |

## Leadership & Decision Responsibility

Jean owns project architecture, ADR adoption, the Cilium flavor and L9-facing semantics/relationship. Rafael owns contract specifications jointly with
Jean; CF owns its published API, so proposed cross-team changes require CF agreement. Corentin owns
AgentBridge implementation and its transport/deployment design. Rafael owns Kubernetes/operator implementation and qualification. Jean retains
the MLS/security decision (`02j.4`), overall demo scope and M8; Corentin owns `02j.9` and `58t.2`. Area leads confirm KPI and delivery changes.
An accepted ADR does not close implementation or external-validation tasks by itself.

**Current ownership — 2026-10-28 reconciliation of the 2026-09-17 assignment:** Corentin owns AgentBridge sender-host delivery under ADR 0041 and the later group/hosted
modes and optional containment (`02j.2`, `02j.7`, `02j.8`) under their existing scope and dates.
These are modes of the AgentBridge flavor, not additional flavors. Supervisor was then deferred; the 2026-11-03 re-scope below replaces it. Scoped operator implementation landed in PR #347 on 2026-10-28;
the accepted identity amendment and bounded protected-NOA/secure-journal qualification followed in PRs #360 and #361, merged on 2026-10-29. Production PKI/CF/CE acceptance remains separate.
Explicit manifests and production packaging retain their separate release qualification. Cilium (`edg`, `edg.1`, `gxf`) and L9 semantic enforcement
(`fm0`, `ses`), including the L9 relationship, now belong to Jean (`jdiaconu`). Beads `assignee` is authoritative for individual work;
historical decision provenance remains in issue history and ADRs. Capacity conflicts go to Jean for explicit sequencing.

**December re-scope — 2026-11-03 ([ADR 0045](decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md)):**
Corentin owns the OpenShell middleware adapter, AgentBridge on OpenShell and the OpenShell upstream
relationship. SHADi sender-host work and its later modes stay his and resume for a later release.
The proxy-owned supervisor is replaced by OpenShell. Jean keeps shared-core/security review and
Rafael API/audit review; Rafael's Sidecar (Kubernetes/Envoy) responsibilities are unchanged.

**Delivery attribution — 2026-10-28:** At Rafael's request, GitHub assignments include both open work and closed delivery issues backed by his merged PRs and Codex sessions. This corrects the earlier implementation assignments for the shared Go/Envoy core, Kubernetes/operator, CF integration, CI and NOA walkthrough. Examples include PRs #297/#300 (core), #305/#267 (CI), #320/#347 (Kubernetes), #322/#334/#345 (Explorer/audit), #326/#340/#341 (CF/demo integration) and #359 (workflow logs). SLIM/SHADi remains Corentin's responsibility, as Rafael explicitly confirmed. Jean retains architecture, external relationships, Area KPI agreement and MAS-Lab coordination. An assignee identifies delivery responsibility; it does not change issue status, establish production qualification or rewrite authorship.

Jean defines L9 semantic requirements; Corentin implements their AgentBridge transport mapping,
and Rafael owns the corresponding API/audit fields. Review changes across these boundaries jointly.

### AgentBridge collaboration with the core team

| Counterpart | Corentin owns | Joint handoff / decision boundary |
|---|---|---|
| **Jean — architecture and shared core** | Adapter design, SLIM lifecycle, implementation, transport tests and deployment evidence | Agree the adapter/core interface; reuse the Go mediation core. Jean reviews changes to common decision, failure and lifecycle behavior and leads the MLS/security decision. Raise scope, capacity and upstream blockers to Jean before changing commitments. |
| **Rafael — CF contracts and audit** | Transport addressing/identity requirements, adapter-to-contract mapping and integration fixtures | Rafael owns API/schema and audit interfaces; jointly verify disposition mapping, identity binding and final evidence. CF contract changes remain agreements with CF, coordinated by Jean and Rafael. |
| **AGNTCY SLIM/SHADI core team** | Day-to-day technical relationship for P9/P10/P11: identify maintainers, clarify supported bindings and versions, steering/subscription ACLs, MLS behavior and hosted extension points | Record named contacts, upstream issues, compatibility results and commitments in Beads (`8gt`, `t5u` and implementation children). Coordinate integration fixes and upstream contributions; Jean supports architectural or roadmap escalation. Assignment does not mean engagement or upstream support is already confirmed. |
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
| CF contract and runtime | Jean/Rafael | Published enforcement and CFN audit APIs consumed by Envoy, SHADi and OpenShell; named local delivery/readback evidence exists. Production CFN/CE compatibility, release-profile audit qualification and proposed response enrichment remain open (`hck.1`, `hck.2`, `2my.1`) |
| AGNTCY SLIM/SHADI | Corentin; Jean as architecture sponsor | Engagement/validation tracked by `-8gt`; do not infer external confirmation from local investigation. Active work with the SHADi maintainers on MCP support (reported by Jean, 2026-11-03); A2A is done |
| NVIDIA OpenShell | Corentin; Jean as architecture sponsor | ADR 0045 dependency for the December OpenShell and AgentBridge deliverables; no engagement recorded |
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
