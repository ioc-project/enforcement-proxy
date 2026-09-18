# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-18T13:42:23Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

60 active, 11 blocked, 10 deferred and 100 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor and automatic injection are deferred. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

None in this snapshot.

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j.9` | Oct 20 integration-profile demo — qualify the existing A2A/SLIM harness | open | P1 | copasseron | 2026-10-20 |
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
| `nib` | Accept CFN enforcement contract evolution | closed | P1 | Rafael Silva (rafaelsi) | — |
| `yz0` | Synchronize demo branch with current main runtimes | closed | P2 | Rafael Silva (rafaelsi) | — |
| `58t.2` | Qualify the AgentBridge reference demo data path | closed | P2 | copasseron | — |
| `02j.1` | AgentBridge relay: A2A/SLIMRPC and native MCP/SLIM | closed | P1 | copasseron | 2026-11-27 |
| `02j.4` | [Discussion] Terminating MLS at the enforcement domain — confidentiality trade | closed | P1 | jdiaconu | 2026-09-25 |
| `03c` | Isolate the SRE demo AgentBridge path against direct SLIM bypass | closed | P1 | Rafael Silva (rafaelsi) | — |
| `pgw` | Resolve GitGuardian incident 691302 after credential remediation | closed | P1 | — | — |
| `xu8` | Remove static passwords from disposable integration databases | closed | P1 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
