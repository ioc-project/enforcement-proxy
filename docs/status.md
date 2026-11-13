# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-13T12:14:32Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

48 active, 16 blocked, 12 deferred and 355 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests), an OpenShell middleware adapter and AgentBridge A2A/MCP over HTTP/1.x on OpenShell; SHADi follows in a later release and OpenShell replaces the supervisor. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `qri3.2` | Specify the OpenShell middleware adapter contract | in_progress | P1 | copasseron | — |
| `qri3.3` | Implement the Go OpenShell middleware service | in_progress | P1 | copasseron | — |
| `qri3.4` | Package the OpenShell profile and AgentBridge-on-OpenShell demo | in_progress | P1 | copasseron | — |
| `qri3.5` | Qualify AgentBridge A2A/MCP over HTTP/1.x on OpenShell with real CF | in_progress | P1 | copasseron | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | open | P1 | copasseron | 2026-09-25 |
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Publish and adopt additive CFN audit variants for OpenShell | open | P1 | rafaelsi | — |
| `s36` | Proposed Envoy boundary evidence publication — scope and readiness review | open | P1 | Rafael Silva (rafaelsi) | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `cgu3` | Integrate OpenShell into the public NOA Minikube Make launcher | closed | P1 | Rafael Silva (rafaelsi) | — |
| `4q9l` | Preserve MCP startup dependency ordering in native OpenShell adoption | closed | P1 | Rafael Silva (rafaelsi) | — |
| `ecq3` | Qualify NOA OpenShell live on native Minikube backend | closed | P1 | Rafael Silva (rafaelsi) | — |
| `f418` | Fence Minikube readiness on the current canonical identity revision | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lvt1` | Remove deleted Go identity shim from NOA Minikube native build | closed | P1 | Rafael Silva (rafaelsi) | — |
| `w1yu` | Qualify real NOA Minikube onboarding and identity replacement for supported adapters | closed | P2 | Rafael Silva (rafaelsi) | — |
| `gpd5` | Rename the open-source repository to ioc-project/enforcement-proxy | closed | P2 | jdiaconu | — |
| `zv0e` | Remove local persistence and BFF; deliver audit directly to CFN | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
