# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-17T12:51:59Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

38 active, 11 blocked, 9 deferred and 487 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests) and OpenShell middleware, including AgentBridge A2A/MCP over HTTP/1.x on OpenShell. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its native MCP/SLIM integration from OSS instead of postponing it; only Envoy and OpenShell are supported, and `shadi` is rejected without fallback. [ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) separately retires Envoy boundary activity publication; Envoy uses existing references and rejects `activity_profile: boundary`. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `18wi` | Complete remaining supported deployment-matrix qualification | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `myg2` | Complete remaining OSS repository protections and release checks | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `3g4f` | Enable Sample Envoy response authorization by default on Compose and Minikube | in_progress | P2 | Rafael Silva (rafaelsi) | — |
| `u7il` | Qualify portable CLI profiles against live CF and fix native startup gaps | in_progress | P2 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Qualify OpenShell CFN audit for the release profile | open | P1 | rafaelsi | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `9j36` | Run standalone MAS demos through generic onboarding without demo launchers | closed | P2 | Rafael Silva (rafaelsi) | — |
| `x2i3` | Keep the current proxy image catalogue and CI publication consistent | closed | P2 | Rafael Silva (rafaelsi) | — |
| `qgjt` | Retire duplicate Make demo dispatch and qualify the application CLI | closed | P2 | Rafael Silva (rafaelsi) | — |
| `b3nz` | Start the repository demos through ioc-proxy-cli | closed | P2 | Rafael Silva (rafaelsi) | — |
| `napb` | Stabilize the Docker Compose adapter profile test on slow runners | closed | P2 | Rafael Silva (rafaelsi) | — |
| `n7d5` | Migrate demo launchers to one v2 onboarding file | closed | P1 | Rafael Silva (rafaelsi) | — |
| `styh` | Simplify Python onboarding and qualify the live acceptance matrix | closed | P2 | Rafael Silva (rafaelsi) | — |
| `sbee` | Support native OpenShell with the v2 onboarding YAML | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
