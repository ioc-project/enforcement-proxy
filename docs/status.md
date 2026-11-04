# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-04T08:11:21Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

53 active, 18 blocked, 12 deferred and 326 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests), an OpenShell middleware adapter and AgentBridge A2A/MCP over HTTP/1.x on OpenShell; SHADi follows in a later release and OpenShell replaces the supervisor. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `lqyw` | Implement ADR 0044 automatic adapter reconciliation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw.9` | Propagate canonical Kubernetes identity for route-free members | in_progress | P1 | Rafael Silva (rafaelsi) | — |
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
| `3tjw` | Bound publication runner disk usage between multi-arch images | closed | P1 | Rafael Silva (rafaelsi) | — |
| `qe6h` | Select host identity CLI in SHADi protocol fixture | closed | P1 | Rafael Silva (rafaelsi) | — |
| `m75b` | Allow main cold native adapter build to finish | closed | P1 | Rafael Silva (rafaelsi) | — |
| `f2he` | Reduce cold adapter CI critical path and identity build dependencies | closed | P1 | Rafael Silva (rafaelsi) | — |
| `iu1h` | Fix remaining PR365 retirement ownership and watch gaps | closed | P1 | Rafael Silva (rafaelsi) | — |
| `bxlq` | Reuse current-run images and caches in adapter CI | closed | P1 | Rafael Silva (rafaelsi) | — |
| `i34y` | Address PR 365 lifecycle isolation and review feedback | closed | P1 | Rafael Silva (rafaelsi) | — |
| `85cr` | Record ADR 0045 December re-scope (Sidecar/OpenShell/AgentBridge; SHADi postponed) | closed | P1 | jdiaconu | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
