# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-21T09:29:03Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

59 active, 11 blocked, 10 deferred and 104 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor and automatic injection are deferred. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

None in this snapshot.

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2ex` | Agree workspace_id and mas_id at the IoC portfolio level, not per-contract | open | P1 | jdiaconu | — |
| `2my.3` | Item-level correlation key for the reference-only submit (trace_id is not enough) | open | P1 | rafaelsi | — |
| `2my.4` | Ingestion ordering: a reference-only submit needs content ingested before CF is called | open | P1 | rafaelsi | — |
| `2my.5` | Reserve room for modify/inject in ioc.cf.enforcement.v1 so adding them later is non-breaking | open | P1 | rafaelsi | — |
| `2my.6` | Set the Enforcement call timeout from CF's aggregate verdict latency (CASA is an input) | open | P1 | jdiaconu | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `9xf.3` | Package and validate explicit Kubernetes/Envoy manifests | open | P1 | copasseron | 2026-10-16 |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `xw9` | Sync with Pavan: how the proxy observes trace_id to coordinate spans | open | P1 | jdiaconu | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `mjx` | Migrate shared demo Fake CE to the CFN gRPC CE contract | closed | P2 | Rafael Silva (rafaelsi) | — |
| `s58` | Add demo-only prompt policy and remove manual NOA route selector | closed | P1 | Rafael Silva (rafaelsi) | — |
| `4ov` | Add NOA trip planner demo through A2A/SLIM AgentBridge | closed | P2 | Rafael Silva (rafaelsi) | — |
| `02j.9` | Oct 20 integration-profile demo — qualify the existing A2A/SLIM harness | closed | P1 | copasseron | 2026-10-20 |
| `nib` | Accept CFN enforcement contract evolution | closed | P1 | Rafael Silva (rafaelsi) | — |
| `yz0` | Synchronize demo branch with current main runtimes | closed | P2 | Rafael Silva (rafaelsi) | — |
| `58t.2` | Qualify the AgentBridge reference demo data path | closed | P2 | copasseron | — |
| `02j.1` | AgentBridge relay: A2A/SLIMRPC and native MCP/SLIM | closed | P1 | copasseron | 2026-11-27 |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
