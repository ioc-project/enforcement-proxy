# Actions

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-10-20T13:28:05Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Ready Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2ex` | Agree workspace_id and mas_id at the IoC portfolio level, not per-contract | open | P1 | jdiaconu | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | open | P1 | copasseron | — |
| `9xf.2.2` | Amend Istio outbound identity after measured phase-zero incompatibility | open | P1 | — | — |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `goak.19` | Demo: depend on the CF stack and keep only the enforcement-specific services | open | P1 | — | — |
| `xw9` | Sync with Pavan: how the proxy observes trace_id to coordinate spans | open | P1 | jdiaconu | — |
| `02j.2` | SLIM group-channel hub + moderator-based admission control | open | P2 | copasseron | 2027-01-29 |
| `02j.7` | Optional containment layer beside the AgentBridge (SHADI shadi_sandbox) | open | P2 | copasseron | 2027-01-29 |
| `1jo` | Add area-owner metadata to Beads records | open | P2 | jdiaconu | — |
| `2my.8` | Lift the modify/inject deferral: specify and implement the content-bearing dispositions | open | P2 | rafaelsi | — |
| `3aam` | NOA: exact call binding and session confirmation for CE content evaluation | open | P2 | — | — |
| `3sm.1` | Proxy admin & configuration surface | open | P2 | rafaelsi | 2026-12-15 |
| `3sm.2` | Observability console — dispositions and traces | open | P2 | rafaelsi | 2026-12-15 |
| `3sm.3` | Define Explorer evidence API and operator workflow | open | P2 | Rafael Silva (rafaelsi) | — |
| `58t.1` | Demo MAS scenario with a shared intent and an intentional misalignment | open | P2 | jdiaconu | — |
| `58t.3` | Integrate a CF-selected CE for semantic reference-demo enforcement | open | P2 | rafaelsi | — |
| `58t.4` | Decision dashboard over audit evidence | open | P2 | rafaelsi | — |
| `bnm1` | Investigate NOA positive-flow failures: LLM502 and sensitive tool-result match | open | P2 | — | — |
| `edg.1` | M7 — Cilium flavor spike | open | P2 | jdiaconu | 2027-01-15 |
| `evl` | Locate or commit specs/architecture.pptx - cited as source of truth but absent | open | P2 | jdiaconu | — |
| `goak.14` | Qualify the SHADi adapter after the platform change | open | P2 | — | — |
| `goak.16` | NOA: MCP pre-call event depends on a private hook of the mcp library | open | P2 | — | — |
| `goak.17` | NOA: model and tool responses are not judged before they reach the caller | open | P2 | — | — |
| `goak.4` | NOA UI: refresh API DNS after same-profile image recreation | open | P2 | — | — |
| `j5d` | Confirm charter KPI targets with Area leads | open | P2 | jdiaconu | — |
| `rn7` | Tell CF: merge and hand over ioc.cf.tracing.v1, or hold it with the deferred workstream | open | P2 | — | — |
| `ses` | RISK: L9 message schema is still evolving | open | P2 | jdiaconu | — |
| `t5u` | RISK: the AgentBridge's 'Strong' non-bypassability rests on a SLIM subscription ACL we cannot find shipped | open | P2 | copasseron | — |
| `x8v` | Specify the supervisor's block form — docs give two incompatible mechanisms, neither specified | open | P2 | — | — |

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `19rk` | PR 333: repair GHA workspace, hermetic fixtures, UI races and runner isolation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `7rdi` | Launch an isolated NOA SHADi Compose demo from main | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.1` | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.3` | Implement Istio MAS adoption operator and Helm package | in_progress | P1 | rafaelsi | — |
| `goak` | NOA Envoy: govern all A2A, MCP and LLM requests | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `goak.2` | Fix NOA policy-block response and adapter-aware UI evidence | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `nke` | Align AgentVerifier replacement with main and qualify demos | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `p5r` | Add Envoy flavour to internal NOA A2A demo | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `q8vq` | Align Kubernetes NOA setup with Compose across lifecycle and traffic | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `s36` | Envoy/Kubernetes black-box activity publication | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `tzm9` | NOA PoC phases 1 and 2 with Fake CE only | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `w694` | Report applied SHADi outcomes and fix isolated NOA delegation failures | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `hy1` | Consolidate NOA into one A2A MAS demo with SHADi and Envoy flavours | in_progress | P2 | Rafael Silva (rafaelsi) | — |

## Blocked Work

| ID | Work | Unmet prerequisite IDs |
|---|---|---|
| 2my.1 | M2 — Reconcile ioc.cf.enforcement.v1 against CF's published v1 and raise the field gaps | 2my.4, xw9, 2my.3, 2ex, 2my.6 |
| 2my.3 | Item-level correlation key for the reference-only submit (trace_id is not enough) | Explicit blocked status; inspect issue |
| 2my.4 | Ingestion ordering for the reference-only submit | Explicit blocked status; inspect issue |
| 2my.5 | Reserve room for modify/inject in ioc.cf.enforcement.v1 so adding them later is non-breaking | Explicit blocked status; inspect issue |
| 2my.6 | Set the Enforcement call timeout from CF's aggregate verdict latency (CASA is an input) | Explicit blocked status; inspect issue |
| 58t.7 | M8 — Two-flavor December prototype and enforcement demo | qmp.2, 58t.5 |
| qmp.2 | M4 — Apply allow and block on a live L9 interaction | 2my.1 |
| 02j.8 | Hosted AgentBridge mode — mediate in-process inside AGNTCY's agentbridge | 8gt |
| 4t7 | Decide whether to ask CF for a GetInfo RPC — it does not exist on the shipped Enforcement service | Explicit blocked status; inspect issue |
| 58t.5 | Demo script & narrative (happy path allowed, misaligned action blocked) | 58t.4, 58t.3, 58t.1 |
| gxf | DISAGREEMENT: does Cilium mediate, or only observe? | edg.1 |
| qpc | Trigger Tome ingestion after merges to main | Explicit blocked status; inspect issue |

P3 and deferred work remain in Beads; readiness is not a new delivery commitment.
