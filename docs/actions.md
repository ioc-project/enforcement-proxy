# Actions

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-10-29T13:14:08Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Ready Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | open | P1 | copasseron | 2026-09-25 |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Publish and adopt the defined CFN audit-record ingestion contract | open | P1 | rafaelsi | — |
| `s36` | Proposed Envoy boundary evidence publication — scope and readiness review | open | P1 | Rafael Silva (rafaelsi) | — |
| `02j.2` | Review and qualify SLIM group-channel mediation with SHADi | open | P2 | copasseron | 2027-01-29 |
| `02j.7` | Review and qualify optional SHADi containment | open | P2 | copasseron | 2027-01-29 |
| `58t.3` | Qualify a CF-selected production CE for semantic enforcement | open | P2 | rafaelsi | — |
| `58t.9` | Define MCP and Envoy HTTP KPI item sets and reporting | open | P2 | rafaelsi | — |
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
| `9xf.2.1` | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | in_progress | P1 | rafaelsi | — |
| `9xf.2.2` | Amend Istio outbound identity after measured phase-zero incompatibility | in_progress | P1 | rafaelsi | — |
| `goak.23` | NOA demos: adopt qualified Istio outbound identity in a separate PR | in_progress | P2 | rafaelsi | — |

## Blocked Work

| ID | Work | Unmet prerequisite IDs |
|---|---|---|
| 2my.1 | Resolve remaining CF enforcement and audit-persistence agreements | hck.2 |
| 58t.7 | M8 — Two-flavor December prototype and enforcement demo | hck.1, 58t.9, vpf.1, 58t.8 |
| 9xf.2.1 | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | 9xf.2.2 |
| hck.3 | Implement and qualify CFN audit-record delivery after contract publication | hck.2 |
| vpf.1 | Qualify both release deployment profiles with real CF and production CE | vpf.2, 58t.3 |
| vpf.2 | Align production packaging with CFN-only audit and no local UI/database | hck.3 |
| 02j.8 | Review and qualify hosted mediation inside AGNTCY AgentBridge | 8gt |
| goak.23 | NOA demos: adopt qualified Istio outbound identity in a separate PR | 9xf.2.2 |
| gxf | DISAGREEMENT: does Cilium mediate, or only observe? | edg.1 |
| qpc | Trigger Tome ingestion after merges to main | Explicit blocked status; inspect issue |

P3 and deferred work remain in Beads; readiness is not a new delivery commitment.
