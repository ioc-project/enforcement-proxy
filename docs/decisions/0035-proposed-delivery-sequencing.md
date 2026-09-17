# 0035 — Proposed delivery sequencing around proven adapters

**Status:** Proposed — 2026-09-17. Owner: Jean, with delivery/KPI owners.
**Would amend:** [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md),
[0023](0023-the-agentbridge-is-the-default-flavor.md) and the charter delivery scope.
The accepted commitment remains three flavors on 2026-12-15 until this proposal is accepted.
Tracked by `-df5`, `-58t.7` and `-j5d`.

## Context

Envoy mediation is implemented on main. AgentBridge integration exists on a separate demo branch.
The supervisor still needs its interception implementation, deployment privilege model and explicit
block form. A three-person team also owns CF contracts, packaging, evidence and validation.

## Proposed decision

Prioritize the AgentBridge integration profile and the existing Envoy path. Package explicit
Kubernetes manifests before automating injection. Move the supervisor out of the December bar
unless a named adopter and a separately validated implementation justify retaining it.
Keep Cilium, hosted/group SLIM modes, SDK, modify/inject and full tracing outside this first build.
Basic trace identity/propagation required by the Envoy composition is distinct from trace export.

## Acceptance before adoption

The delivery owner records the supervisor decision, the replacement milestone scope, capacity,
KPI denominators and any changed dates in Beads. Update charter, roadmap and affected ADR status
pointers together. Do not infer scope approval from the existence of this proposed ADR.

## Consequences

No immediate schedule change. Developers can progress on existing core/adapter integration while
this scope proposal is evaluated. The current release bar remains visible in the architecture.
