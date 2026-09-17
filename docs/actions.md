# Actions

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-17T09:35:23Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Ready Work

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
| `02j.2` | SLIM group-channel hub + moderator-based admission control | open | P2 | copasseron | 2027-01-29 |
| `02j.7` | Optional containment layer beside the AgentBridge (SHADI shadi_sandbox) | open | P2 | copasseron | 2027-01-29 |
| `1jo` | Add area-owner metadata to Beads records | open | P2 | jdiaconu | — |
| `2my.8` | Lift the modify/inject deferral: specify and implement the content-bearing dispositions | open | P2 | rafaelsi | — |
| `3sm.1` | Proxy admin & configuration surface | open | P2 | rafaelsi | 2026-12-15 |
| `3sm.2` | Observability console — dispositions and traces | open | P2 | rafaelsi | 2026-12-15 |
| `4t7` | Decide whether to ask CF for a GetInfo RPC — it does not exist on the shipped Enforcement service | open | P2 | rafaelsi | — |
| `58t.1` | Demo MAS scenario with a shared intent and an intentional misalignment | open | P2 | jdiaconu | — |
| `58t.2` | Qualify the AgentBridge reference demo data path | open | P2 | copasseron | — |
| `58t.3` | Integrate a CF-selected CE for semantic reference-demo enforcement | open | P2 | rafaelsi | — |
| `edg.1` | M7 — Cilium flavor spike | open | P2 | copasseron | 2027-01-15 |
| `evl` | Locate or commit specs/architecture.pptx - cited as source of truth but absent | open | P2 | jdiaconu | — |
| `j5d` | Confirm charter KPI targets with Area leads | open | P2 | jdiaconu | — |
| `rn7` | Tell CF: merge and hand over ioc.cf.tracing.v1, or hold it with the deferred workstream | open | P2 | — | — |
| `ses` | RISK: L9 message schema is still evolving | open | P2 | copasseron | — |
| `slj` | Settle the route table's item_kind vocabulary and correct the sample | open | P2 | — | — |
| `t5u` | RISK: the AgentBridge's 'Strong' non-bypassability rests on a SLIM subscription ACL we cannot find shipped | open | P2 | copasseron | — |
| `x8v` | Specify the supervisor's block form — docs give two incompatible mechanisms, neither specified | open | P2 | — | — |

## In Progress

None in this snapshot.

## Blocked Work

| ID | Work | Unmet prerequisite IDs |
|---|---|---|
| 02j.1 | SLIMRPC relay: A2A and MCP over SLIM | 02j.4 |
| 2my.1 | M2 — Reconcile ioc.cf.enforcement.v1 against CF's published v1 and raise the field gaps | 2my.4, xw9, 2my.3, 2ex, 2my.6 |
| 58t.7 | M8 — Three-flavor December prototype and enforcement demo | df5.2, qmp.2, 9xf.2, 58t.5, 02j.1 |
| df5.2 | Supervisor core: PID-1 process supervision + mediation entrypoint | 2my.1, x8v |
| qmp.2 | M4 — Apply allow and block on a live L9 interaction | 2my.1 |
| 02j.8 | Hosted AgentBridge mode — mediate in-process inside AGNTCY's agentbridge | 8gt |
| 58t.4 | Decision dashboard over audit evidence | 58t.2 |
| 58t.5 | Demo script & narrative (happy path allowed, misaligned action blocked) | 58t.4, 58t.2, 58t.3, 58t.1 |
| gxf | DISAGREEMENT: does Cilium mediate, or only observe? | edg.1 |
| qpc | Trigger Tome ingestion after merges to main | Explicit blocked status; inspect issue |

P3 and deferred work remain in Beads; readiness is not a new delivery commitment.
