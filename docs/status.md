# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-03T10:02:56Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

46 active, 14 blocked, 14 deferred and 316 closed records.

Accepted ADRs 0035/0041 set December 15 delivery to SHADi AgentBridge sender authorization and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `lqyw` | Implement ADR 0044 automatic adapter reconciliation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `yb4e` | Fix PR 365 integration runner disk exhaustion | in_progress | P1 | Rafael Silva (rafaelsi) | — |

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
| `i34y` | Address PR 365 lifecycle isolation and review feedback | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw.8` | Complete live adapter qualification and open implementation draft PR | closed | P1 | — | — |
| `lqyw.7` | Validate ADR0044 implementation outside demo deployments | closed | P1 | — | — |
| `8x76` | Automate version-tag promotion of validated GHCR images | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw.5` | Publish automatic adapter setup templates and deployments | closed | P1 | — | — |
| `lqyw.6` | Complete shared setup reload and lifecycle coverage | closed | P1 | — | — |
| `lqyw.1` | Validate and bind deployment-supplied canonical identities | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw.3` | Complete SHADi automatic setup and runtime fencing | closed | P1 | — | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
