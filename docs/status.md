# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-18T12:38:55Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

65 active, 13 blocked, 10 deferred and 92 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor and automatic injection are deferred. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `03c` | Isolate the SRE demo AgentBridge path against direct SLIM bypass | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `xu8` | Remove static passwords from disposable integration databases | in_progress | P1 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j.4` | [Discussion] Terminating MLS at the enforcement domain — confidentiality trade | open | P1 | jdiaconu | 2026-09-25 |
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
| `hlc` | Reconcile PR310 with direct item content decision contract | closed | P1 | — | — |
| `06w` | Request logging and best-effort audit | closed | P1 | rafaelsi | 2026-10-30 |
| `06w.1` | Complete AuditRecord schema acceptance and future TraceItem mapping | closed | P1 | rafaelsi | 2026-10-30 |
| `ypu` | Do not mark Envoy local reset or timeout replies as completed upstream responses | closed | P2 | — | — |
| `t9w` | Allow filtering audit records with unspecified returned disposition | closed | P2 | — | — |
| `z1x` | Honor cancellation and release native resources in local A2A compatibility server | closed | P2 | — | — |
| `e90` | Refresh dated ADR validation clarification and AgentBridge isolation evidence notes | closed | P3 | — | — |
| `93s` | Fix Envoy peer-binding integration on clean GitHub runners | closed | P1 | — | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
