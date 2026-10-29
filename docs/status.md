# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-10-29T13:14:08Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

48 active, 16 blocked, 13 deferred and 299 closed records.

Accepted ADRs 0035/0041 set December 15 delivery to SHADi AgentBridge sender authorization and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `9xf.2.1` | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | in_progress | P1 | rafaelsi | — |
| `9xf.2.2` | Amend Istio outbound identity after measured phase-zero incompatibility | in_progress | P1 | rafaelsi | — |
| `goak.23` | NOA demos: adopt qualified Istio outbound identity in a separate PR | in_progress | P2 | rafaelsi | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | open | P1 | copasseron | 2026-09-25 |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Publish and adopt the defined CFN audit-record ingestion contract | open | P1 | rafaelsi | — |
| `s36` | Proposed Envoy boundary evidence publication — scope and readiness review | open | P1 | Rafael Silva (rafaelsi) | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `q8vq` | Align Kubernetes NOA setup with Compose across lifecycle and traffic | closed | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.3` | Implement Istio MAS adoption operator and Helm package | closed | P1 | rafaelsi | — |
| `7zk` | Resolve ownership of real-time cognitive challenge detection | closed | P3 | copasseron | — |
| `4t7` | Decide whether to ask CF for a GetInfo RPC — it does not exist on the shipped Enforcement service | closed | P2 | rafaelsi | — |
| `1jo` | Add area-owner metadata to Beads records | closed | P2 | jdiaconu | — |
| `evl` | Use current architecture Markdown instead of the unavailable slide deck | closed | P2 | jdiaconu | — |
| `goak.20` | policy-ce: carry over the evidence documentation of the removed Fake CE README | closed | P3 | — | — |
| `tzm9` | Review remaining NOA integration-profile callback and Store evidence | closed | P1 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
