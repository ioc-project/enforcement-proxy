# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-14T11:42:12Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

48 active, 13 blocked, 16 deferred and 443 closed records.

Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests) and OpenShell middleware, including AgentBridge A2A/MCP over HTTP/1.x on OpenShell. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its native MCP/SLIM integration from OSS instead of postponing it; only Envoy and OpenShell are supported, and `shadi` is rejected without fallback. [ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) separately retires Envoy boundary activity publication; Envoy uses existing references and rejects `activity_profile: boundary`. Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `18wi` | Run live deployment matrix for PR 396 review fixes | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `1wba` | Retire SHADi flavor before OSS release | in_progress | P1 | copasseron | — |
| `dzt3` | Migrate both demos across all adapters and infrastructures to the setup CLI | in_progress | P1 | Rafael Silva (rafaelsi) | — |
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
| `3sqs` | Separate static compatibility from installation-bound live qualification evidence | closed | P2 | Rafael Silva (rafaelsi) | — |
| `vg4d` | Qualify generic onboarding with the example MAS | closed | P3 | Rafael Silva (rafaelsi) | — |
| `vg4d.6` | Qualify example MAS live with isolated real CF and failure recovery | closed | P3 | Rafael Silva (rafaelsi) | — |
| `vg4d.5` | Exercise generic onboarding with example MAS and fix reproducible gaps | closed | P3 | Rafael Silva (rafaelsi) | — |
| `owou` | Simplify reader-facing documentation references | closed | P3 | copasseron | — |
| `dcbn` | Apply response gate review to Kubernetes, CI and rollout defaults | closed | P2 | rafaelsi | — |
| `6nod` | Integrate merged CF metadata and review A2A response delivery | closed | P2 | Rafael Silva (rafaelsi) | — |
| `34ed` | Pin API and CFN to the merge of CF #197 | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
