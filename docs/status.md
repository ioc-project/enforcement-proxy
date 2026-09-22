# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-22T12:43:44Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

59 active, 17 blocked, 11 deferred and 106 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor and automatic injection are deferred. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

None in this snapshot.

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2ex` | Agree workspace_id and mas_id at the IoC portfolio level, not per-contract | open | P1 | jdiaconu | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `9xf.3` | Package and validate explicit Kubernetes/Envoy manifests | open | P1 | copasseron | 2026-10-16 |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `xw9` | Sync with Pavan: how the proxy observes trace_id to coordinate spans | open | P1 | jdiaconu | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `qmp.4` | Define and operationalize best-effort audit journal guarantees | closed | P2 | rafaelsi | — |
| `02j.10` | Use one SLIM endpoint in AgentBridge | closed | P2 | Rafael Silva (rafaelsi) | — |
| `mjx` | Migrate shared demo Fake CE to the CFN gRPC CE contract | closed | P2 | Rafael Silva (rafaelsi) | — |
| `s58` | Add demo-only prompt policy and remove manual NOA route selector | closed | P1 | Rafael Silva (rafaelsi) | — |
| `4ov` | Add NOA trip planner demo through A2A/SLIM AgentBridge | closed | P2 | Rafael Silva (rafaelsi) | — |
| `02j.9` | Oct 20 integration-profile demo — qualify the existing A2A/SLIM harness | closed | P1 | copasseron | 2026-10-20 |
| `nib` | Accept CFN enforcement contract evolution | closed | P1 | Rafael Silva (rafaelsi) | — |
| `yz0` | Synchronize demo branch with current main runtimes | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
