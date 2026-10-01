# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/generate_docs.py -->

Export snapshot: **2026-09-30T09:04:17Z**. Regenerate with `python3 scripts/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

59 active, 17 blocked, 10 deferred and 110 closed records.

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
| `nhg` | Fix CFN registration and audit database bootstrap for demos | closed | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.4` | DECISION: use Istio injection for the first automatic Kubernetes adoption path | closed | P1 | Rafael Silva (rafaelsi) | — |
| `3te` | Publish Kubernetes Helm chart as a GHCR OCI artifact | closed | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.3` | Package and validate explicit Kubernetes/Envoy manifests | closed | P1 | copasseron | 2026-10-16 |
| `qmp.4` | Define and operationalize best-effort audit journal guarantees | closed | P2 | rafaelsi | — |
| `02j.10` | Use one SLIM endpoint in AgentBridge | closed | P2 | Rafael Silva (rafaelsi) | — |
| `mjx` | Migrate shared demo Fake CE to the CFN gRPC CE contract | closed | P2 | Rafael Silva (rafaelsi) | — |
| `s58` | Add demo-only prompt policy and remove manual NOA route selector | closed | P1 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
