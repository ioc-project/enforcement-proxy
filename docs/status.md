# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-10-30T11:21:33Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

44 active, 14 blocked, 13 deferred and 306 closed records.

Accepted ADRs 0035/0041 set December 15 delivery to SHADi AgentBridge sender authorization and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

None in this snapshot.

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | open | P1 | copasseron | 2026-09-25 |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Publish and adopt the defined CFN audit-record ingestion contract | open | P1 | rafaelsi | — |
| `s36` | Proposed Envoy boundary evidence publication — scope and readiness review | open | P1 | Rafael Silva (rafaelsi) | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `11g0` | Remove obsolete docs/superpowers plans from main | closed | P2 | Rafael Silva (rafaelsi) | — |
| `x0rg` | Document automatic adapter discovery and continuous reconciliation in ADR 0044 | closed | P2 | Rafael Silva (rafaelsi) | — |
| `18ba` | Publish main Beads export automatically without stale Dolt or unintended reopening | closed | P1 | rafaelsi | — |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | closed | P1 | rafaelsi | — |
| `goak.23` | NOA demos: qualify protected Istio identity and secure journal | closed | P2 | rafaelsi | — |
| `9xf.2.1` | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | closed | P1 | rafaelsi | — |
| `9xf.2.2` | Amend Istio outbound identity after measured phase-zero incompatibility | closed | P1 | rafaelsi | — |
| `q8vq` | Align Kubernetes NOA setup with Compose across lifecycle and traffic | closed | P1 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
