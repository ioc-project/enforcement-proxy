# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-10-06T09:44:34Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

59 active, 17 blocked, 10 deferred and 119 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Accepted ADR 0037 returns automatic injection to planned work after the explicit path and keeps it outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

None in this snapshot.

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
| `a4i` | Clean local test Docker resources and validate both demo E2E paths | closed | P2 | Rafael Silva (rafaelsi) | — |
| `5mw` | Align local demos with published activity span contract | closed | P2 | Rafael Silva (rafaelsi) | — |
| `dcb` | Adopt published CFN activity span contract in proxy adapters | closed | P1 | Rafael Silva (rafaelsi) | — |
| `4jy` | Implement strict Demo CE reference rejection and qualify ADR36 limits | closed | P1 | Rafael Silva (rafaelsi) | — |
| `nph` | Validate fresh AgentBridge E2E using Demo CE and current OXP API | closed | P2 | Rafael Silva (rafaelsi) | — |
| `f63` | Compact ADR36 and align enforcement proposal specifications | closed | P2 | Rafael Silva (rafaelsi) | — |
| `8bk` | Probe proposed activity availability with real demo through native AgentBridge | closed | P2 | Rafael Silva (rafaelsi) | — |
| `e53` | Qualify span reference forwarding through proxy and agentbridge | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
