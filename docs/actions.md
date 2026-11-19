# Actions

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-27T11:17:57Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Ready Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | open | P1 | copasseron | 2026-09-25 |
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Qualify OpenShell CFN audit for the release profile | open | P1 | rafaelsi | — |
| `s36` | Proposed Envoy boundary evidence publication — scope and readiness review | open | P1 | Rafael Silva (rafaelsi) | — |
| `02j.2` | Review and qualify SLIM group-channel mediation with SHADi | open | P2 | copasseron | 2027-01-29 |
| `02j.7` | Review and qualify optional SHADi containment | open | P2 | copasseron | 2027-01-29 |
| `58t.3` | Qualify a CF-selected production CE for semantic enforcement | open | P2 | rafaelsi | — |
| `58t.9` | Define Envoy HTTP and OpenShell A2A/MCP KPI item sets and reporting | open | P2 | rafaelsi | — |
| `edg.1` | M7 — Cilium flavor spike | open | P2 | jdiaconu | 2027-01-15 |
| `goak.16` | NOA: MCP pre-call event depends on a private hook of the mcp library | open | P2 | — | — |
| `goak.17` | NOA: model and tool responses are not judged before they reach the caller | open | P2 | — | — |
| `j5d` | Confirm charter KPI targets with Area leads | open | P2 | jdiaconu | — |
| `rn7` | Agree CF tracing handoff or continued hold after PR #294 closed without merge | open | P2 | — | — |
| `ses` | RISK: L9 message schema is still evolving | open | P2 | jdiaconu | — |
| `t5u` | RISK: production SLIM identity, steering and bypass controls need qualification | open | P2 | copasseron | — |

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `18wi` | Run live deployment matrix for PR 396 review fixes | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `7i7d` | Mediate native SHADi provider HTTP through trusted IPC and qualify local integration | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `c078` | Align managed CF stacks with SCOPE deployment contract in CF #139 | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `myg2` | Prepare external contribution CI, dependency fixes, image licensing and repository protections | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `bwuz` | Standardize published proxy image names on ioc-<component> | in_progress | P2 | Rafael Silva (rafaelsi) | — |
| `ijdf` | Prepare a reference-only MasLab authorization adapter | in_progress | P2 | beryder | — |
| `ra6u` | Propose stdio metadata for MasLab MCP tool authorization | in_progress | P2 | beryder | — |
| `vnwy` | Migrate Cognition Fabric integration to ioc-project | in_progress | P2 | Rafael Silva (rafaelsi) | — |
| `x2dt` | Review and refresh MasLab proxy PRs 383 and 388 | in_progress | P2 | beryder | — |

## Blocked Work

| ID | Work | Unmet prerequisite IDs |
|---|---|---|
| 2my.1 | Resolve remaining CF enforcement and audit-persistence agreements | hck.2 |
| 58t.7 | M8 — December prototype: Sidecar, OpenShell and AgentBridge on OpenShell | hck.1, 58t.9, vpf.1, 58t.8 |
| vpf.1 | Qualify both release deployment profiles with real CF and production CE | vpf.2, 58t.3 |
| vpf.2 | Align production packaging with CFN-only audit and no local UI/database | hck.2 |
| 02j.8 | Review and qualify hosted mediation inside AGNTCY AgentBridge | 8gt |
| 6an0 | Configure and qualify GitHub Projects enrollment for the current organization | Explicit blocked status; inspect issue |
| gxf | DISAGREEMENT: does Cilium mediate, or only observe? | edg.1 |
| ra6u | Propose stdio metadata for MasLab MCP tool authorization | ijdf |

P3 and deferred work remain in Beads; readiness is not a new delivery commitment.
