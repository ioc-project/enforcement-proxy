# 0041 - SHADi sender verifier replaces the SLIM relay

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted - 2026-10-07, implementation plan approved by Corentin.
**Amends:** [0010](0010-slim-mediation-endpoint-flavor.md),
[0025](0025-the-agentbridge-mediates-with-slim-alone.md),
[0026](0026-the-agentbridge-has-two-mediation-modes.md),
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md),
[0031](0031-slim-addressing-travels-as-registered-extra-keys.md) and
[0035](0035-proposed-delivery-sequencing.md), only for the AgentBridge flavor.

> **Delivery-timing amendment — 2026-11-03:** Accepted [ADR 0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) postpones SHADi sender authorization
> to a later, undated release: A2A is done, while the MCP support being developed with the SHADi
> maintainers needs more time than December allows. This design, its code and its evidence remain
> accepted and on main; AgentBridge's December enforcement point is the OpenShell adapter. SHADi
> returns once MCP support is in a supported upstream revision, with renewed CF/OXP qualification.

## Context

Unmodified upstream SHADi exposes a synchronous sender `AgentVerifier`. The
sender PoC established that this public extension can consult an external service
before handing an A2A message to transport. A middle terminating relay and a
private hook fork are unnecessary for this sender-only scope.

## Decision

Replace the default AgentBridge relay with trusted Rust hosts, pinned to upstream
SHADi `9d7d3b166d5c88f033951ba0dca913c49422b75f`. Reusable verifier/host code lives
outside demos. Hosts communicate directly over SLIM and install our verifier
through public APIs. Keep destination/signature/membership checks at receivers,
but add no external receiver authorization gate. Replies are observations.

Use one small mTLS Go adapter for authorization, sharing the existing CF client,
decision logic, deadlines, capture policy, journal, controller and PostgreSQL.
Certificate-bound operator configuration determines MAS/source/allowed peer DIDs.
Only explicit CF allow permits sending; all other results fail closed. Envoy's
adapter, failure semantics, peer binding, Wasm and deployment artifacts remain.

Submit the already-published activity trace/span pair, not the in-flight send
span. Store send/evaluation/message identities separately. Keep CF's protobuf
unchanged and allocate `ioc.adapter=shadi_verifier`; this profile has no fabricated
session ID. Demo-owned OXP publication stays outside reusable enforcement code.

Add typed authorization and linked sender response/error audit variants. Neither
asserts an applied transport outcome. Response capture has its own fields and
limits; response records do not increment decision metrics. Delivery remains
bounded, asynchronous and best effort.

Retire native MCP relay enforcement with the central relay. Preserve ungoverned
demo MCP/LLM functionality. No universal non-bypassability, content-aware CF API,
receiver gate, production MLS or complete sandbox coverage is claimed.

## Qualification and Rollout

The controlled test runs real SHADi/direct SLIM, mTLS, the Go adapter, controller
and PostgreSQL with a clearly labeled CF contract fixture. Independent execution
counts verify allow/block/outage and concurrent correlation. This is not real
CF/OXP qualification. Each migrated Financial, SRE and NOA scenario must separately
exercise its real dependencies and published activity. Existing Envoy and
Kubernetes regressions remain required.

Delete the old relay runtime and its exclusive CI/dependencies only after those
replacement gates pass. Until then, retained legacy code is a migration fallback,
not evidence that native MCP remains part of the new sender flavor.

Contract: [SHADi sender authorization](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/shadi-verifier.md).

**Implementation evidence, 2026-10-08:** Financial, SRE, NOA ingress and NOA
internal A2A passed real CF/OXP qualification, including denial/outage checks and
exact published activity correlation. See the [run evidence](../../qualification/docker-compose/noa/README.md).
The old relay runtime and exclusive build/test dependencies are removed.
This is demo qualification, not production security or Kubernetes acceptance.
