# 0035 — Delivery sequencing around proven adapters

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-09-17, explicitly approved by Jean (`jdiaconu`).
**Amends:** [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md),
[0023](0023-the-agentbridge-is-the-default-flavor.md) and the charter delivery scope.
The December commitment is now **two flavors: AgentBridge relay and Kubernetes/Envoy**, still
on **2026-12-15**. The filename is retained for existing links.
Tracked by `-df5`, `-58t.7`, `-9xf.3` and `-j5d`.

> **Delivery-scope amendment — 2026-11-03:** Accepted [ADR 0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) replaces the December flavor set:
> Sidecar (Kubernetes/Envoy via explicit manifests), an OpenShell supervisor-middleware adapter and
> AgentBridge A2A/MCP over HTTP/1.x on OpenShell. SHADi sender authorization moves to a later
> release. December 15 stays unchanged. Two-flavor and SHADi-lead statements below are historical.

## Context

Envoy mediation is implemented on main. AgentBridge integration exists on a separate demo branch.
The supervisor still needs its interception implementation, deployment privilege model and explicit
block form. A three-person team also owns CF contracts, packaging, evidence and validation.
No named supervisor adopter and validated implementation have been recorded to justify retaining
that flavor in the December release.

## Decision

Prioritize the AgentBridge integration profile and the existing Envoy path. Package and validate
explicit Kubernetes manifests before automating discovery/injection. The December release does
not require the operator; its implementation follows proven explicit deployment.

Defer the supervisor without a replacement date. Reintroducing it requires a named adopter,
a separately validated implementation (including transparent interception, explicit denial and
privilege/threat model), and an explicit capacity/scope decision. Its accepted design is retained;
this decision changes delivery scope, not its interception semantics or implementation ownership.

Cilium, hosted/group SLIM modes, SDK, modify/inject and full tracing stay outside this first build.
Basic trace identity/propagation required by ADR 0030 remains part of the Envoy composition.
AgentBridge remains the lead/default flavor; Kubernetes remains the primary production substrate.
A2A and MCP acceptance remain distinct. October's integration demo is not the full December bar.

## Delivery and ownership

- Corentin owns AgentBridge qualification/relay delivery and explicit Kubernetes deployment.
  The existing October 16 deployment target now covers manifests (`9xf.3`); automated injection
  (`9xf.2`) is deferred without a new date. October 20 AgentBridge integration and November 27
  relay targets remain unchanged. This removes supervisor and operator implementation from his
  first-release workload; it does not assert a measured capacity estimate.
- Jean owns shared-core/Envoy architecture, L9 semantics, security review and integrated demo
  scope (`58t.7`). Rafael owns API contracts, audit evidence and UI. Their review boundaries
  remain in [team assignments](../team-assignments.md).
- M8 and deployment packaging (`58t.7`, `vpf`) now require both committed flavors, explicit
  allow/block/CF-failure behavior, real CF/production-CE integration, independent upstream
  assertions, controlled audit evidence and measured latency by December 15.
- Supervisor work (`df5`, `df5.2`) loses its November 27 target. It remains deferred work,
  not completed work. M8 no longer depends on it or automated injection, and now depends on
  explicit-manifest qualification (`9xf.3`).

## KPI scope and external agreements

Coverage and disposition-fidelity targets remain 100% over independently enumerated,
supported/configured test items **per committed flavor and protocol**: AgentBridge A2A/MCP
and Envoy HTTP. Supervisor, groups, hosted mode, opaque HTTPS and unmatched routes are outside
this release's denominator and must be disclosed as excluded, not counted as covered.
Expected audit records must be queryable with zero observed drops in controlled acceptance runs;
this is not a crash-durability guarantee. The production-CE target remains unchanged.

Numeric latency targets, venue evidence and Area KPI sign-off remain open in `j5d`; this local
scope approval does not represent external confirmation. The CF exact-item input alternatives in
[ADR 0033](0033-content-availability-and-item-identity-before-enforcement.md) are superseded by ADR 0036
(recorded 2026-10-29).

## Consequences

The release is narrower, with the same December date. Charter, roadmap generation, dependency
edges and packaging/demo acceptance must reflect two flavors. Historical three-flavor decisions
remain readable with amendment pointers. Unsupported adapters cannot contribute to the release's
coverage claim, and supervisor or injection work must not silently re-enter its critical path.
