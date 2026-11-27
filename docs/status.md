# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-11-27T13:35:21Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

50 active, 13 blocked, 12 deferred and 398 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests), an OpenShell middleware adapter and AgentBridge A2A/MCP over HTTP/1.x on OpenShell; SHADi follows in a later release and OpenShell replaces the supervisor. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `18wi` | Run live deployment matrix for PR 396 review fixes | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `7i7d` | Mediate native SHADi provider HTTP through trusted IPC and qualify local integration | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `c078` | Align managed CF stacks with SCOPE deployment contract in CF #139 | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `myg2` | Prepare external contribution CI, dependency fixes, image licensing and repository protections | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `qri3` | OpenShell flavor: supervisor middleware adapter and AgentBridge on OpenShell | in_progress | P1 | copasseron | 2026-12-15 |
| `bwuz` | Standardize published proxy image names on ioc-<component> | in_progress | P2 | Rafael Silva (rafaelsi) | — |
| `vnwy` | Migrate Cognition Fabric integration to ioc-project | in_progress | P2 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `58t.8` | Provision MAS-Lab and record the first versioned enforcement run | open | P1 | jdiaconu | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | open | P1 | copasseron | 2026-09-25 |
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `goak` | NOA Envoy mediation: current coverage and remaining qualification | open | P1 | Rafael Silva (rafaelsi) | — |
| `hck.1` | Qualify the supported CFN and production CE release combination | open | P1 | jdiaconu | — |
| `hck.2` | Qualify OpenShell CFN audit for the release profile | open | P1 | rafaelsi | — |
| `s36` | Proposed Envoy boundary evidence publication — scope and readiness review | open | P1 | Rafael Silva (rafaelsi) | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `k8iw` | Wire and qualify the A2A response gate in NOA Minikube | closed | P2 | Rafael Silva (rafaelsi) | — |
| `bwrp` | Assert zero downstream bytes while the native response decision is pending | closed | P2 | Rafael Silva (rafaelsi) | — |
| `noav` | Fence informational responses before enabling the A2A response gate | closed | P1 | Rafael Silva (rafaelsi) | — |
| `tlhe` | Review A2A response withholding and qualify deployments and demos before commit | closed | P1 | Rafael Silva (rafaelsi) | — |
| `y8z0` | Envoy A2A JSON response gate using existing CFN disposition and SCOPE evidence | closed | P1 | Rafael Silva (rafaelsi) | — |
| `kwak` | Scope Kubernetes leader election to installation identity | closed | P1 | copasseron | — |
| `6fe2` | Rename protected-proxy image to envoy-runtime | closed | P2 | Rafael Silva (rafaelsi) | — |
| `z1vz` | Stabilize native OpenShell readiness qualification under CI load | closed | P1 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
