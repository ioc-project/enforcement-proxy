# 0039 - Experimental SHADi hooks reuse the enforcement core

**Status:** Accepted - 2026-10-01, for the user-approved experimental increment.
Aligned with main on 2026-10-07; tracked by `ioc-scaling-enforcement-proxy-c3s`.
Runtime qualification is separate from acceptance. ADR 0038 remains the separate
Envoy/Kubernetes black-box publication proposal, not an AgentBridge publisher.

## Context

A pinned SHADi fork provides sender authorization before A2A transport and receiver
authorization after DID verification, before agent execution. The hooks expose
metadata, with verified plaintext only at the receiver, and no SLIM session ID.
The upstream PR was closed without merging. The existing Go relay remains supported.

## Decision

Add an mTLS HTTP hook adapter to the existing Go mediation core. An operator-owned
mapping binds each bridge certificate URI to MAS, agent, DID, logical SLIM name
and permitted peers. Neither Python payload nor source headers establish identity.
The adapter calls the same CF client and requires explicit allow. Failure, timeout
and unsupported dispositions fail closed. No CE or policy implementation is added.

Use the published CF activity-reference contract unchanged: MAS, source,
destination, trace and span IDs. Each proposed message is published by the trusted
application host using its OTel SDK before either gate. The complete W3C
traceparent travels in the fork's `correlation_id`; both gates preserve that
reference, rather than creating a new activity. The Go adapter neither publishes
activities nor reads OXP. The demo CE retrieves the exact proposed content from OXP.
Register `ioc.adapter=shadi_hooks` and
`ioc.shadi.point=sender|receiver` alongside `ioc.transport=slim`. Session metadata
is optional only for that hosted profile; relay validation remains unchanged.
Logical SLIM identity labels come from configuration, not a claimed session lookup.
Plaintext may be captured locally but must not enter CF `extra`.

Preserve audit `span_id` at field 23 and add typed authorization context at field 24:
point, evaluation ID and message ID. These are completed authorization evaluations,
not completed agent executions. Applied outcome and upstream state must be
unspecified. Legacy relay/Envoy records retain their existing strict invariants.
The controller, PostgreSQL, read API, redaction policy and asynchronous best-effort
journal are reused. No response observation or independent aggregator is introduced.

The Financial Assistant under `demos/docker-compose` selects SHADi or Envoy, sharing business logic,
CF, audit storage and UI. Three A2A edges are governed. Credit MCP and real LLM
calls remain functional but outside enforcement/observation. SHADi workers use
generic stdio behind trusted hosts and kernel restrictions; ordinary Envoy agents
use official A2A HTTP SDKs. There is no central SLIM router in the SHADi profile.

## Scope of amendment

This amends ADRs 0026/0035 only to permit an experimental hosted PoC, not to change
the release commitment or claim upstream extension support. It amends ADR 0030
only to permit a minimal Rust demonstration host for SHADi's native interfaces;
CF, policy application decisions and evidence services remain Go. ADR 0031 gains
the explicit hosted metadata profile. ADR 0029 gains an authorization-only record
variant without changing queue durability or controller ownership.

## Consequences

- Pin SHADi `ae3be834c8203e339403c2600cd082d3d0f62a3d`; document it as an experimental
  fork, with a local-source development override. It is not SHADi main.
- Per-gate decisions increase CF calls: normal three-edge SHADi requests make six
  evaluations; Envoy makes three. This is not an execution-count metric.
- Sandbox probes and independent execution counters demonstrate only the tested
  Linux configuration. They do not establish production non-bypassability.
- Validation must include mTLS binding, denial at both gates, outages, correlation,
  real controller/PostgreSQL round-trips, OXP activity references, content denial
  and profile isolation. Production CE policy,
  response observations and MCP/LLM coverage need separate work.
