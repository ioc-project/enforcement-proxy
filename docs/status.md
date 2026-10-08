# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-10-08T13:37:47Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

64 active, 17 blocked, 10 deferred and 136 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Accepted ADR 0037 returns automatic injection to planned work after the explicit path and keeps it outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). Content-aware enforcement requires the unresolved CF item/input agreement; basic adapter development can continue. See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `9xf.2.1` | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.3` | Implement Istio MAS adoption operator and Helm package | in_progress | P1 | rafaelsi | — |
| `nke` | Align AgentVerifier replacement with main and qualify demos | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `s36` | Envoy/Kubernetes black-box activity publication | in_progress | P1 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2ex` | Agree workspace_id and mas_id at the IoC portfolio level, not per-contract | open | P1 | jdiaconu | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | open | P1 | copasseron | — |
| `9xf.2.2` | Amend Istio outbound identity after measured phase-zero incompatibility | open | P1 | — | — |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `xw9` | Sync with Pavan: how the proxy observes trace_id to coordinate spans | open | P1 | jdiaconu | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `1oa` | Fix PR323 GitHub Actions failures after main alignment | closed | P1 | Rafael Silva (rafaelsi) | — |
| `0ao` | Align PR 323 with execution-mode demo layout on main | closed | P2 | Rafael Silva (rafaelsi) | — |
| `h1j` | Group Compose demos by execution mode | closed | P2 | Rafael Silva (rafaelsi) | — |
| `c4j` | Remove retired native relay and exclusive repo fixtures | closed | P1 | Rafael Silva (rafaelsi) | — |
| `c3s` | Align PR 323 SHADi hooks with current main and AgentBridge SLIM flavour | closed | P1 | Rafael Silva (rafaelsi) | — |
| `ith` | Align SRE and NOA demos with hosted SHADi hooks and qualify all demo profiles | closed | P1 | Rafael Silva (rafaelsi) | — |
| `ktj` | Investigate Istio injection and black-box gaps for Financial Assistant Kubernetes demo | closed | P1 | Rafael Silva (rafaelsi) | — |
| `8k6` | Group SLIM demos under demos/shadi and rerun E2E | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
