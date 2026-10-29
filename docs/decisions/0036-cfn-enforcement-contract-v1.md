# 0036 — CFN enforcement contract evolution

> Update 2026-10-28: Rafael withdrew the proposed Enforcement `GetInfo` RPC as
> unnecessary (`4t7` closed). References below retain the historical proposal;
> it is no longer a pending CF agreement. See the [current contract](../specs/enforcement-contract.md).

> Update 2026-10-29: [0038](0038-black-box-activity-publication-at-the-mediation-boundary.md) was
> accepted as an experimental, opt-in Envoy/Kubernetes profile. For uninstrumented Envoy workloads
> in that profile only, the proxy boundary may produce the referenced activity. The application
> producer rule below is otherwise unchanged. [0033](0033-content-availability-and-item-identity-before-enforcement.md)
> is now recorded as superseded by this ADR.

**Status:** Accepted — 2026-09-18; amended at Rafael's request on 2026-10-02.
**Amends:** [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md),
[0013](0013-allow-block-first-modify-and-inject-deferred.md) and
[0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md).
The October amendment replaces the September direct-input selection from
[0033](0033-content-availability-and-item-identity-before-enforcement.md).
CFN published the span extension in PR #24 on 2026-10-02.

## Context

The proxy calls CFN, which selects CEs and returns one disposition. CF owns the protobuf.
The published request identifies a trace, not an individual activity. Multiple activities can
share a trace, and the normal Observe MCP span becomes readable only after execution.

CASA's [requirements](https://github.com/cisco-eti/ioc-governance-casa-ce/blob/main/docs/requirements.md)
require activity-specific evidence and authorization lineage before a decision. The current
OXP REST API can expose a separately published proposed activity, but our tests have not
qualified exact-pair validation, held-request integrity or complete decision evidence.

## Decision

Keep the reference-only, blocking `ioc.cf.enforcement.v1.Enforcement.GetDisposition` boundary.
The proxy applies the result; CF owns CE selection and orchestration.

Add only `span_id` to the payload, allocated by CF as field 5:

```proto
message GetDispositionPayload {
  string mas_id = 1;
  string source_agent_id = 2;
  string destination_agent_id = 3;
  string trace_id = 4;
  string span_id = 5;
}
```

The activity reference is the pair: a nonzero 32-character lowercase hex trace ID and
16-character lowercase hex span ID. No separate event ID, body, digest or `DecisionItem`
is added. Registered `extra` metadata remains governed by [0031](0031-slim-addressing-travels-as-registered-extra-keys.md).

Application/Observe instrumentation creates and publishes the protected activity's context
and evidence before authorization. The proxy preserves the agreed protocol activity carrier,
not a transport wrapper or new proxy span. CF passes the same reference to its CE; retries
retain it. Generating IDs or flushing telemetry does not guarantee OXP read visibility.

Reuse the current OXP REST API and collector. Qualification must prove scoped exact-pair
retrieval, required causal evidence and a match to the final held request before execution.
Prevent untracked argument or destination changes after publication. A completed proposed
span is a tested integration option, not an automatic Observe SDK feature or a required new
OXP endpoint.

CASA retrieves tool definitions presented to the LLM through OXP and authoritative definitions
from the trusted catalogue, directly or through OXP with source provenance. Availability and
activity correlation remain unqualified; no tool-definition fields are added to the payload.

Allow/block remain the only executable actions; modify/inject are rejected. Retain the proposed
denial reason, deciding-component identity and endpoint-level `GetInfo` evolution in the
[enforcement spec](../specs/enforcement-contract.md#activity-span-reference-target).
These additions are not published, and generic capabilities do not prove activity-reference support.

Use one bounded decision budget, including evidence readiness. Fail-closed is default;
explicit availability/timeout fail-open records degradation. Invalid references, identity,
unsupported profiles and response-contract violations are rejected under either posture.

## Consequences

Implementation update — 2026-10-06: the proxy consumes CFN commit `d7525b9`, sends the typed
span reference through Envoy and AgentBridge, and rejects invalid references under either posture.
CFN preserves that field in CE `EvaluateRequest` field 18. Rollout requires a compatible CFN release.
Factual update — 2026-10-07: the audit journal now preserves the submitted activity span in a
dedicated field, with additive protobuf and database support; historical records may omit it.

The AgentBridge demo proves plumbing and pre-execution reads using a custom proposed span,
not semantic authorization. Wrong-trace and changed-argument cases still passed the fixture:
adding `span_id` alone is not sufficient. Evidence completeness, integrity, authorization lineage
and the configured latency budget remain acceptance gates.

Contract details and acceptance gates are specified in the
[enforcement spec](../specs/enforcement-contract.md#activity-span-reference-target).
