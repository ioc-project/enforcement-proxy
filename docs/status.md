# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-09T12:05:22Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

48 active, 16 blocked, 12 deferred and 345 closed records.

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
| `bs3z` | Align current docs and Beads with main after 0.0.2-alpha | closed | P2 | Rafael Silva (rafaelsi) | — |
| `qri3.1` | Pin an OpenShell revision with supervisor middleware and record contract risk | closed | P1 | copasseron | — |
| `zfx1` | Keep optional Go cache export from blocking CI builds | closed | P2 | rafaelsi | — |
| `goak.24` | Qualify native NOA demos with dual CFN audit persistence | closed | P2 | rafaelsi | — |
| `hck.3` | Implement and qualify CFN audit-record delivery after contract publication | closed | P1 | rafaelsi | — |
| `1bt2` | Qualify current main demos on isolated Minikube with Envoy and SHADi | closed | P1 | Rafael Silva (rafaelsi) | — |
| `tfo7` | Align Kubernetes demo and deployment component names with Compose | closed | P2 | Rafael Silva (rafaelsi) | — |
| `qljy` | Investigate intermittent native Envoy activation rejection during live Minikube qualification | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
