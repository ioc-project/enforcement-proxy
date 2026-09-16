# 0033 — Enforcement Proxy owns the v1 CFN contract

**Status:** Accepted — 2026-09-14. Consolidates the proxy-facing contract decisions in
[0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md),
[0013](0013-allow-block-first-modify-and-inject-deferred.md), and
[0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md). Those ADRs
remain the historical record of the decisions that led here.

## Context

The Enforcement Proxy calls the Cognition Fabric Node (CFN), not a Cognition Engine directly.
The Enforcement Proxy team owns the proxy-facing contract. CFN implements that contract: it
resolves the submitted reference, selects and invokes the appropriate Cognition Engines, and
returns one enforcement disposition for the mediated item.

The published contract already establishes the package, service, blocking behavior, reference-only
request, and the initial disposition enum. CEs may use their own authorization vocabulary, while
the enforcement surface uses an action that the proxy applies. This ADR records the CFN-owned,
CE-agnostic boundary and freezes the v1 scope without pretending that deferred content-bearing
actions are implemented.

## Decision

### Contract owner and boundary

The Enforcement Proxy team owns and defines the proxy-facing CFN contract:

- package: `ioc.cf.enforcement.v1`;
- service: `Enforcement`;
- live-path RPC: `GetDisposition`;
- capability RPC: `GetInfo`.

CFN is the implementing service. The proxy has no CE registry, CE connection, or CE-chain
orchestration. CFN is responsible for CE selection, fan-out, ordering, aggregation, and the
single response returned to the proxy, within this contract.

### `GetDisposition`

`GetDisposition` is a blocking, synchronous call on the live mediation path. Its request is
reference-only and contains the mediated interaction's identity envelope:

```text
extra:   optional string-to-string metadata envelope
payload:
  mas_id
  source_agent_id
  destination_agent_id
  trace_id
```

The request does not carry conversational content. CFN resolves the content and trajectory context
from its ingestion and management-plane state. `workspace_id` is not exposed to the proxy and is
resolved inside CFN. `mediation_item_id` is not part of v1; item-level correlation remains a future
extension once CFN accepts the proposal.

The request fields are semantic identifiers, not transport-specific Envoy fields. `action_class` and
direction are resolved from CFN-side context for the v1 scope. The registered `extra` keys from
[ADR 0031](0031-slim-addressing-travels-as-registered-extra-keys.md) carry the transport
discriminator, item kind, SLIM addressing, and L9 episode URN; adding first-class typed fields for
them remains deferred.

### Disposition vocabulary

The CFN wire contract uses enforcement actions:

- `ACTION_ALLOW` — forward the mediated item unchanged;
- `ACTION_BLOCK` — stop the mediated item before delivery;
- `ACTION_MODIFY` — named for forward compatibility but forbidden in v1;
- `ACTION_INJECT` — named for forward compatibility but forbidden in v1.

A CE policy denial maps to CFN's enforcement action `BLOCK`. CASA's authorization result `DENY` is
one concrete mapping. CE decision vocabulary and CFN actions are intentionally not interchangeable:
the CE describes its policy decision; CFN describes what the enforcement proxy must apply.

CFN MUST NOT return `ACTION_MODIFY` or `ACTION_INJECT` in v1. A proxy receiving either action
before the deferred contract is adopted MUST fail explicitly; it must not reinterpret the action as
`BLOCK` or `ALLOW`. The enum values remain named so that the deferred target is visible and future
wire additions do not reuse their numbers.

### Denial details

Every `ACTION_BLOCK` returned from a CE policy denial carries a machine-readable denial reason:

- `DEVIATES_FROM_INTENT`;
- `MISSING_CONTEXT`.
- `POLICY_VIOLATION`.

The v1 response shape reserves field 3 for compatibility and adds these fields:

- `denial_reason` — the machine-readable reason above;
- `reason` — a human-readable or diagnostic explanation;
- `deciding_component_identity` — the stable identity of the decision source: the CE whose verdict
  CFN selected, or the CFN aggregation component when its policy determines the disposition.

The canonical protobuf response shape, including `DenialReason`, field types, and field numbers,
is specified in [`enforcement-contract.md`](../specs/enforcement-contract.md#response).
`ACTION_BLOCK` requires a non-unspecified denial reason and a non-empty deciding component identity;
`ACTION_ALLOW` requires an unspecified denial reason and a non-empty deciding component identity.
`reason` is an optional diagnostic string and must not contain mediated content or credentials.

`deciding_component_identity` is required for every valid v1 disposition. This permits CFN to use
single-CE, priority, quorum, or other aggregation policies without pretending that one CE decided a
multi-CE outcome. If CFN cannot provide a disposition or identify its decision source, it returns a
transport error and the proxy records degradation rather than fabricating an identity.

The existing `modify` boolean is retained only for wire compatibility and MUST be `false` in v1;
`action` is authoritative and v1 callers must not use `modify` as permission to change content. A
future content-bearing response must define replacement or patch semantics before `MODIFY` is
enabled.

The response must contain a real `reserved 3;` declaration. The reserved number must not be reused
for content or another response field.

### `GetInfo`

`GetInfo` is a non-live-path capability-discovery RPC. It describes the effective capabilities of
the CFN endpoint under its routing and aggregation policy, not an individual CE's private metadata.
Its response exposes:

- `contract_version` — the version of the proxy-facing CFN contract;
- `supported_actions` — the actions CFN can return in the advertised scope. v1 advertises only
  `ALLOW` and `BLOCK`; a CE policy denial maps to `BLOCK` at the CFN boundary;
- `supported_action_classes` — typed L9 interaction classes, not outcome actions. The enum defines
  `INTERACTION_CLASS_UNSPECIFIED`, `INTERACTION_CLASS_MCP_TOOL_CALL`,
  `INTERACTION_CLASS_A2A_DELEGATION`, and `INTERACTION_CLASS_AGENT_RESPONSE`. The response contains
  only the concrete classes for which the CFN endpoint can guarantee a contract-compliant v1
  disposition; request/response direction is orthogonal to the class.

`GetInfo` takes an empty request. Its response is an endpoint-level contract statement, not a dump
of CE metadata and not a mechanical intersection or union of CE capabilities. CFN may advertise an
interaction class when its configured routing and aggregation policy can guarantee a
contract-compliant disposition for that class, including by routing that class to a suitable subset
of CEs. CFN must not advertise a class it cannot support under that policy.

Because the v1 request is empty, `GetInfo` makes no per-CE, per-check, or per-request
implementation claim. In particular, which check or matcher strategy a CE uses may vary by check
or request and is outside this contract.

The canonical protobuf shape and field numbers are specified in
[`enforcement-contract.md`](../specs/enforcement-contract.md#capability-discovery). Fields after
`supported_action_classes` remain available for additive capability discovery when the proxy has a
contractual use for them.

`GetInfo` MUST NOT expose workspace identifiers, mediated content, trace identifiers, or internal CE
topology.

### Request context and `extra`

For v1, `action_class` and `direction` are derived by CFN from its resolved ingestion and
management-plane context. They are not added to the proxy request. The registered `extra` keys
defined by [ADR 0031](0031-slim-addressing-travels-as-registered-extra-keys.md) carry the transport
discriminator, item kind, SLIM addressing, and L9 episode URN. CFN and its CEs must ignore unknown
keys for authorization; they may not change the disposition. A future contract may promote
registered keys to first-class typed fields.

### Timeout and error semantics

The proxy supplies a configurable end-to-end deadline covering the CFN aggregate and the network
round trip. The current proxy default is two seconds, but that value is operational configuration,
not a hardcoded CFN wire-contract constant. CFN must propagate and honor the caller deadline;
internal CE calls must not extend the external contract beyond it. The measured p95/p99 is an
operational tuning value, not a different wire contract.

`GetDisposition` returns `ACTION_BLOCK` for a CE policy denial. It does not turn service or contract
failures into a policy denial. The v1 error mapping is:

- `DEADLINE_EXCEEDED` — the end-to-end deadline expired;
- `NOT_FOUND` — the referenced MAS does not exist or cannot be resolved;
- `UNAVAILABLE` — CFN or a required CE dependency is unavailable;
- `INVALID_ARGUMENT` — the request is malformed or missing required identity fields;
- `INTERNAL` — CFN encountered an implementation or upstream contract violation.

For any of these errors, the proxy applies its configured failure posture, with `fail_closed` as
the default, and records the classified degradation trigger. The proxy must not synthesize a CE
denial reason for a transport error.

### CFN implementation boundary

CFN implements the contract and owns CE selection, fan-out, ordering, and aggregation. The current
single-CASA lookup and HTTP `/authorize` path are implementation gaps against this boundary; they
do not make CASA a proxy-facing contract dependency. CFN must converge on the CE contract and
aggregate behavior without moving CE orchestration into the proxy.

### Deferred v1 items

The following are explicitly outside the v1 wire closure and must not be inferred as accepted
fields or behaviors:

- `mediation_item_id` and the associated ingestion-ordering protocol;
- content, replacement, patch, and attribution semantics for `MODIFY`/`INJECT`;
- first-class typed fields for the transport, item kind, SLIM addressing, and L9 episode URN that
  currently travel as registered `extra` keys;
- transport-specific discriminators and SLIM addressing;
- additional CE-chain diagnostic fields beyond `deciding_component_identity` and the v1 denial
  details.

## Consequences

- CFN and its CEs can use different terminology internally while preserving an unambiguous wire
  action: a CE policy denial becomes CFN `BLOCK`; CASA `DENY` is one such mapping.
- The published proto needs additive response/capability work for the denial details and `GetInfo`;
  this ADR does not itself change the proto or generated code.
- CFN's current direct single-CASA implementation is an implementation gap against the contract's
  orchestration boundary, not a reason to change the proxy-facing contract.
- The proxy continues to apply dispositions and to fail closed by default when CFN cannot provide
  one; it never makes a policy decision locally.
- Future changes that enable `MODIFY`, `INJECT`, item-level correlation, or transport-specific
  addressing require a new ADR or an explicit amendment to this decision.
