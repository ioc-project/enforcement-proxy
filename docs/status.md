# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-04T08:38:38Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

45 active, 12 blocked, 10 deferred and 430 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests) and OpenShell middleware, including AgentBridge A2A/MCP over HTTP/1.x on OpenShell. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its native MCP/SLIM integration from OSS instead of postponing it; only Envoy and OpenShell are supported, and `shadi` is rejected without fallback. [ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) separately retires Envoy boundary activity publication; Envoy uses existing references and rejects `activity_profile: boundary`. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `18wi` | Run live deployment matrix for PR 396 review fixes | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `1wba` | Retire SHADi flavor before OSS release | in_progress | P1 | copasseron | — |
| `myg2` | Prepare external contribution CI, dependency fixes, image licensing and repository protections | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `3g4f` | Enable Sample Envoy response authorization by default on Compose and Minikube | in_progress | P2 | Rafael Silva (rafaelsi) | — |
| `vnwy` | Migrate Cognition Fabric integration to ioc-project | in_progress | P2 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Qualify OpenShell CFN audit for the release profile | open | P1 | rafaelsi | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `7i7d` | Mediate native SHADi provider HTTP through trusted IPC and qualify local integration | closed | P1 | Rafael Silva (rafaelsi) | — |
| `02j` | AgentBridge flavor: SHADi sender authorization over direct SLIM | closed | P1 | copasseron | — |
| `02j.8` | Review and qualify hosted mediation inside AGNTCY AgentBridge | closed | P2 | copasseron | 2027-01-29 |
| `02j.7` | Review and qualify optional SHADi containment | closed | P2 | copasseron | 2027-01-29 |
| `02j.2` | Review and qualify SLIM group-channel mediation with SHADi | closed | P2 | copasseron | 2027-01-29 |
| `t5u` | RISK: production SLIM identity, steering and bypass controls need qualification | closed | P2 | copasseron | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | closed | P1 | copasseron | 2026-09-25 |
| `4q0t` | Track rustls alerts blocked by pinned SLIM/MLS crypto dependencies | closed | P1 | — | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
