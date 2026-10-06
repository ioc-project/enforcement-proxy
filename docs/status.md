# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-10-06T13:58:02Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

60 active, 17 blocked, 10 deferred and 125 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Accepted ADR 0037 returns automatic injection to planned work after the explicit path and keeps it outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `s36` | AgentBridge black-box proposed activity publication | in_progress | P1 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2ex` | Agree workspace_id and mas_id at the IoC portfolio level, not per-contract | open | P1 | jdiaconu | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | open | P1 | copasseron | — |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `xw9` | Sync with Pavan: how the proxy observes trace_id to coordinate spans | open | P1 | jdiaconu | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `z78` | Align NOA demo with white-box OXP activity enforcement flow | closed | P1 | Rafael Silva (rafaelsi) | — |
| `0ka` | NOA A2A profile: mediate real moderator-to-specialist delegation | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lp5` | Make demo pre-decision OXP publication verification reproducible | closed | P2 | Rafael Silva (rafaelsi) | — |
| `dhd` | Probe OXP proposed-activity visibility before decision in isolated runtime | closed | P2 | Rafael Silva (rafaelsi) | — |
| `cx0` | Validate SRE and Financial E2E decisions against real OXP context | closed | P1 | Rafael Silva (rafaelsi) | — |
| `8av` | Fix MCP network outage fixture status for ADR36 fail-open | closed | P1 | Rafael Silva (rafaelsi) | — |
| `a4i` | Clean local test Docker resources and validate both demo E2E paths | closed | P2 | Rafael Silva (rafaelsi) | — |
| `5mw` | Align local demos with published activity span contract | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
