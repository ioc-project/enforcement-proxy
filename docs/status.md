# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-16T14:38:08Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

37 active, 11 blocked, 9 deferred and 481 closed records.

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
| `styh` | Simplify Python onboarding and qualify the live acceptance matrix | closed | P2 | Rafael Silva (rafaelsi) | — |
| `sbee` | Support native OpenShell with the v2 onboarding YAML | closed | P2 | Rafael Silva (rafaelsi) | — |
| `nu9h` | Document the single-file Python onboarding path in the portal and CLI | closed | P2 | Rafael Silva (rafaelsi) | — |
| `axo6` | Harden shared client identities, MCP validation and Docker ownership recovery | closed | P1 | Rafael Silva (rafaelsi) | — |
| `90h3` | Consolidate cooperative Envoy lifecycle and requalify the single YAML onboarding | closed | P1 | Rafael Silva (rafaelsi) | — |
| `k3kq` | Finish Python onboarding quickstart, runnable examples and diagnostics | closed | P2 | Rafael Silva (rafaelsi) | — |
| `149v` | Qualify multi-agent Python onboarding on live Kubernetes with CF | closed | P2 | Rafael Silva (rafaelsi) | — |
| `0f97` | Validate Python and Compose against isolated real Cognition Fabric | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
