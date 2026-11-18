# Actions

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-18T14:04:52Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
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
| `rgv5` | Preserve SHADi authorization audit when activation expires after CF allow | open | P2 | — | — |
| `rn7` | Agree CF tracing handoff or continued hold after PR #294 closed without merge | open | P2 | — | — |
| `ses` | RISK: L9 message schema is still evolving | open | P2 | jdiaconu | — |
| `t5u` | RISK: production SLIM identity, steering and bypass controls need qualification | open | P2 | copasseron | — |
| `zx55` | Align CLI dry-run flags with supported plan actions | open | P2 | — | — |

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `jcry` | Close Envoy protected-route bypasses and verify SHADi/OpenShell boundaries | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `qri3.2` | Specify the OpenShell middleware adapter contract | in_progress | P1 | copasseron | — |
| `qri3.3` | Implement the Go OpenShell middleware service | in_progress | P1 | copasseron | — |
| `qri3.4` | Package the OpenShell profile and AgentBridge-on-OpenShell demo | in_progress | P1 | copasseron | — |
| `qri3.5` | Qualify AgentBridge A2A/MCP over HTTP/1.x on OpenShell with real CF | in_progress | P1 | copasseron | — |

## Blocked Work

| ID | Work | Unmet prerequisite IDs |
|---|---|---|
| 2my.1 | Resolve remaining CF enforcement and audit-persistence agreements | hck.2 |
| 58t.7 | M8 — December prototype: Sidecar, OpenShell and AgentBridge on OpenShell | hck.1, 58t.9, qri3.5, vpf.1, 58t.8 |
| qri3.3 | Implement the Go OpenShell middleware service | qri3.2 |
| qri3.4 | Package the OpenShell profile and AgentBridge-on-OpenShell demo | hck.2, qri3.3 |
| qri3.5 | Qualify AgentBridge A2A/MCP over HTTP/1.x on OpenShell with real CF | qri3.4 |
| vpf.1 | Qualify both release deployment profiles with real CF and production CE | qri3.4, vpf.2, 58t.3 |
| vpf.2 | Align production packaging with CFN-only audit and no local UI/database | hck.2 |
| 02j.8 | Review and qualify hosted mediation inside AGNTCY AgentBridge | 8gt |
| 6an0 | Configure and qualify GitHub Projects enrollment for the current organization | Explicit blocked status; inspect issue |
| gxf | DISAGREEMENT: does Cilium mediate, or only observe? | edg.1 |
| qpc | Trigger Tome ingestion after merges to main | Explicit blocked status; inspect issue |

P3 and deferred work remain in Beads; readiness is not a new delivery commitment.
