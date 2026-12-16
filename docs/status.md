# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-16T09:35:39Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

37 active, 11 blocked, 9 deferred and 467 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests) and OpenShell middleware, including AgentBridge A2A/MCP over HTTP/1.x on OpenShell. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its native MCP/SLIM integration from OSS instead of postponing it; only Envoy and OpenShell are supported, and `shadi` is rejected without fallback. [ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) separately retires Envoy boundary activity publication; Envoy uses existing references and rejects `activity_profile: boundary`. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `18wi` | Complete remaining supported deployment-matrix qualification | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `myg2` | Complete remaining OSS repository protections and release checks | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `3g4f` | Enable Sample Envoy response authorization by default on Compose and Minikube | in_progress | P2 | Rafael Silva (rafaelsi) | — |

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
| `6uee` | Discover Kubernetes workloads from rendered manifests in CLI init | closed | P2 | Rafael Silva (rafaelsi) | — |
| `4qdl` | Discover Compose workloads in CLI init and generate MAS registration | closed | P2 | Rafael Silva (rafaelsi) | — |
| `g9wo` | Focus the public portal and README on current enforcement behavior | closed | P3 | copasseron | — |
| `hjkm` | Reconcile complete Beads backlog with implemented scope and remaining acceptance | closed | P2 | — | — |
| `j3c.3` | Cognitive-observability emit from the SDK | closed | P3 | rafaelsi | — |
| `58t` | Reference MAS demo foundation and walkthrough | closed | P2 | rafaelsi | 2026-12-15 |
| `goak` | NOA Envoy base integration | closed | P1 | Rafael Silva (rafaelsi) | — |
| `vnwy` | Migrate Cognition Fabric integration to ioc-project | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
