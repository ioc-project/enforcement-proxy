# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-17T09:35:23Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

71 active, 14 blocked, 7 deferred and 67 closed records.

The December 15 commitment remains three flavors; proposed ADR 0035 is not a scope change. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

None in this snapshot.

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j.4` | [Discussion] Terminating MLS at the enforcement domain — confidentiality trade | open | P1 | jdiaconu | 2026-09-25 |
| `02j.9` | Oct 20 integration-profile demo — qualify the existing A2A/SLIM harness | open | P1 | copasseron | 2026-10-20 |
| `06w.1` | Complete AuditRecord schema acceptance and future TraceItem mapping | open | P1 | rafaelsi | 2026-10-30 |
| `2ex` | Agree workspace_id and mas_id at the IoC portfolio level, not per-contract | open | P1 | jdiaconu | — |
| `2my.3` | Item-level correlation key for the reference-only submit (trace_id is not enough) | open | P1 | rafaelsi | — |
| `2my.4` | Ingestion ordering: a reference-only submit needs content ingested before CF is called | open | P1 | rafaelsi | — |
| `2my.5` | Reserve room for modify/inject in ioc.cf.enforcement.v1 so adding them later is non-breaking | open | P1 | rafaelsi | — |
| `2my.6` | Set the Enforcement call timeout from CF's aggregate verdict latency (CASA is an input) | open | P1 | jdiaconu | — |
| `3af` | Enforce metadata registry values and bind the decision subject to the actual peer | open | P1 | rafaelsi | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `8pu` | Verify shared Go mediation semantics across adapters | open | P1 | jdiaconu | — |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | open | P1 | copasseron | 2026-10-16 |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `jgp` | Publish and verify recovered Beads state across checkouts | open | P1 | — | — |
| `ukb` | Verify remaining CI integration coverage and document fork limitations | open | P1 | — | — |
| `xw9` | Sync with Pavan: how the proxy observes trace_id to coordinate spans | open | P1 | jdiaconu | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `23c` | Align supporting docs and roadmap with AgentBridge ownership | closed | P2 | jdiaconu | — |
| `duc` | Assign AgentBridge delivery and core-team relationships to Corentin | closed | P2 | jdiaconu | — |
| `tx4` | Reconcile architecture, ADRs and support documentation with implementation | closed | P1 | jdiaconu | — |
| `c8w` | CLAUDE.md and AGENTS.md name -2my.1 as the head of the critical path; it is blocked by 10 deps | closed | P3 | jdiaconu | — |
| `qj3` | docs/README.md says architecture.md describes 'the three bands'; architecture.md says 'Two bands' | closed | P3 | jdiaconu | — |
| `8er` | AGENTS.md has diverged from CLAUDE.md and duplicates its Beads block | closed | P2 | jdiaconu | — |
| `qmp.1` | Bootstrap backend Go module & Envoy L7 filter skeleton | closed | P1 | jdiaconu | 2026-09-04 |
| `0w8` | Date inversion: M1 (-qmp.1, 2026-09-04) is due before its blocker -2my.1 (2026-09-11) | closed | P2 | jdiaconu | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
