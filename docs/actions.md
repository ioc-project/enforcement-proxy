# Actions

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-11T16:07:28Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Ready Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Qualify OpenShell CFN audit for the release profile | open | P1 | rafaelsi | — |
| `58t.3` | Qualify a CF-selected production CE for semantic enforcement | open | P2 | rafaelsi | — |
| `58t.9` | Define Envoy HTTP and OpenShell A2A/MCP KPI item sets and reporting | open | P2 | rafaelsi | — |
| `ctgg` | Support MCP stdio applications in generic MAS onboarding | open | P2 | — | — |
| `edg.1` | M7 — Cilium flavor spike | open | P2 | jdiaconu | 2027-01-15 |
| `goak.16` | NOA: MCP pre-call event depends on a private hook of the mcp library | open | P2 | — | — |
| `goak.17` | NOA: model and tool responses are not judged before they reach the caller | open | P2 | — | — |
| `j5d` | Confirm charter KPI targets with IoC leads | open | P2 | jdiaconu | — |
| `lhg5` | Add a cooperative HTTP authorization adapter for MasLab | open | P2 | — | — |
| `rn7` | Agree CF tracing handoff or continued hold after PR #294 closed without merge | open | P2 | — | — |
| `ses` | RISK: L9 message schema is still evolving | open | P2 | jdiaconu | — |
| `sm8v.14` | Track post-review release hardening separately | open | P2 | copasseron | — |
| `y4md` | Investigate Docker inspection deadlines during concurrent MAS enrollment | open | P2 | — | — |

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `18wi` | Run live deployment matrix for PR 396 review fixes | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `1wba` | Retire SHADi flavor before OSS release | in_progress | P1 | copasseron | — |
| `dzt3` | Migrate both demos across all adapters and infrastructures to the setup CLI | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `myg2` | Prepare external contribution CI, dependency fixes, image licensing and repository protections | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `3g4f` | Enable Sample Envoy response authorization by default on Compose and Minikube | in_progress | P2 | Rafael Silva (rafaelsi) | — |
| `vnwy` | Migrate Cognition Fabric integration to ioc-project | in_progress | P2 | Rafael Silva (rafaelsi) | — |

## Blocked Work

| ID | Work | Unmet prerequisite IDs |
|---|---|---|
| 2my.1 | Resolve remaining CF enforcement and audit-persistence agreements | hck.2 |
| 58t.7 | M8 — December prototype: Sidecar, OpenShell and AgentBridge on OpenShell | hck.1, 58t.9, vpf.1, 58t.8 |
| vpf.1 | Qualify both release deployment profiles with real CF and production CE | vpf.2, 58t.3 |
| vpf.2 | Align production packaging with CFN-only audit and no local UI/database | hck.2 |
| 6an0 | Configure and qualify GitHub Projects enrollment for the current organization | Explicit blocked status; inspect issue |
| d12p | Support stdio transport metadata for MasLab MCP tool authorization | lhg5 |
| gxf | DISAGREEMENT: does Cilium mediate, or only observe? | edg.1 |

P3 and deferred work remain in Beads; readiness is not a new delivery commitment.
