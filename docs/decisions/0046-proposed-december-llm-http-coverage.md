# 0046 - Include configured LLM HTTP routes in December Envoy/OpenShell coverage

> **Scope update - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) retires
> SHADi instead of preserving the postponement described below. This LLM proposal
> remains Proposed; the retirement does not adopt its release-coverage amendment.

**Status:** Proposed - 2026-11-03. Not accepted; does not change the release gate.

**Proposed amendment:** [0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md),
coverage and exclusions only. Preserve its December 15 date and postponed SHADi delivery.

## Context

The NOA Envoy demo already selects model HTTP routes. The OpenShell integration work uses the
same native NOA HTTP clients and real model provider, with an explicit canonical provider ID.
ADR 0045 excludes agent-to-LLM routes from the December denominator. Demonstrating a route in
a development profile cannot silently expand that accepted commitment.

## Proposed decision

Include explicitly configured agent-to-LLM HTTP requests for Envoy and OpenShell only, alongside
their configured A2A and MCP routes. For OpenShell this means inspected HTTP/1.x requests matching
the exact method, scheme, host, port and path; no query-bearing target in the initial profile.
Use the shared reference-only CF contract and existing native activity references. Missing or
ambiguous references deny. No local policy engine, provider-identity alias, body mutation or
invented successful execution is permitted.

Report denominators separately by adapter and protocol. Require real CF/CE allow/block/outage,
native OXP activity lookup, concurrency correlation, independent destination effects and measured
latency for the selected model routes before counting them. Streaming response observation does
not establish complete response capture or client delivery.

## Preserved boundaries

- SHADi remains postponed and its LLM path remains ungoverned. No SHADi code or scope change.
- Browser-to-moderator ingress and telemetry exports are not business authorization gates.
- MCP initialization/discovery are protocol control, not governed tool executions.
- HTTP/2/3, gRPC/SLIM, opaque TLS, `tls: skip`, unmatched destinations and post-upgrade WebSocket
  frames remain excluded from this profile. Upstream capability is not installed coverage.
- No universal non-bypassability claim, guaranteed audit delivery or production semantic rating.
- Audit remains the existing bounded shared journal. CFN ingestion is still pending.

## Consequences

Until accepted, keep LLM demonstrations labeled development qualification, outside ADR 0045's
December KPI denominator. Acceptance would require corresponding release/KPI records and named
runtime evidence; this proposal supplies neither approval nor a passing live run.
