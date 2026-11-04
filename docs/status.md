# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-04T11:47:39Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

54 active, 18 blocked, 11 deferred and 329 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests), an OpenShell middleware adapter and AgentBridge A2A/MCP over HTTP/1.x on OpenShell; SHADi follows in a later release and OpenShell replaces the supervisor. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `k3ds` | Import the SHADi host cache in its own native build step | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw` | Implement ADR 0044 automatic adapter reconciliation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `o8o7` | Publish qualified native OCI images without QEMU rebuilds | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `yb4e` | Fix PR 365 integration runner disk exhaustion | in_progress | P1 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | open | P1 | copasseron | 2026-09-25 |
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Publish and adopt the defined CFN audit-record ingestion contract | open | P1 | rafaelsi | — |
| `qri3.1` | Pin an OpenShell revision with supervisor middleware and record contract risk | open | P1 | copasseron | — |
| `s36` | Proposed Envoy boundary evidence publication — scope and readiness review | open | P1 | Rafael Silva (rafaelsi) | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `lqyw.2` | Migrate NOA Docker and Minikube demos to canonical adapter setup | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw.9` | Propagate canonical Kubernetes identity for route-free members | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw.10` | Recover SHADi Pods after lost credential installation acknowledgement | closed | P1 | Rafael Silva (rafaelsi) | — |
| `3tjw` | Bound publication runner disk usage between multi-arch images | closed | P1 | Rafael Silva (rafaelsi) | — |
| `qe6h` | Select host identity CLI in SHADi protocol fixture | closed | P1 | Rafael Silva (rafaelsi) | — |
| `m75b` | Allow main cold native adapter build to finish | closed | P1 | Rafael Silva (rafaelsi) | — |
| `f2he` | Reduce cold adapter CI critical path and identity build dependencies | closed | P1 | Rafael Silva (rafaelsi) | — |
| `iu1h` | Fix remaining PR365 retirement ownership and watch gaps | closed | P1 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
