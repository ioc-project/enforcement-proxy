# NOA Envoy Full Request Coverage

## Requirements and boundary

Build the MAS from the sibling upstream sample without copying or modifying its
business code. Preserve the moderator, three specialists, MCP tools and UI.
Use `make demo name=noa adapter=<envoy|shadi|none> infra=docker`.

Envoy must mediate ingress, three A2A send/stream destinations, specialist MCP
tool/control calls and four agent LLM clients. Its 17 exact routes bind configured
source certificate URI SANs to fixed destinations and clusters. The Go core asks
CF for dispositions and fails closed on dependency failure. A denied request must
not reach its protected upstream.

SHADi covers ingress/A2A through trusted sender hosts. LLM/MCP remain direct and
instrumented in that profile. Native Observe events do not imply enforcement.

## Configuration and evidence contract

The demo owns declarative
[Envoy YAML](../../demos/docker-compose/noa/envoy/envoy.yaml) and
[sidecar YAML](../../demos/docker-compose/noa/envoy/sidecar-spec.yaml).
The shared preparer provisions development certificates and binds MAS/gateway values.
The centralized listener selects `mediation.inbound` for requests it receives,
including LLM/MCP calls leaving agents. No outbound listener is configured.

Retain mTLS, verified gateway HTTPS, Wasm -> Go -> router order, exact rewrites,
GET-only readiness and no catch-all forwarding route. Structural regression tests
must keep the forwarding and mediation tables aligned.

Publish the held request in OXP before dispatch. Correlate trace/span,
MAS/source/destination, exact bytes and SHA256 with audit and ClickHouse.
Native Observe uses `OTLP_HTTP_ENDPOINT=http://otel-collector:4318`.
The six custom Start/End aliases are removed; CASA mapping is outside this repository.

## Runtime qualification

On 2026-10-10 the declarative configuration passed the real Envoy validator.
The normal CF/OXP run used all three specialists plus MCP and the configured LLM:
300 Observe spans, A2A sent/received 3/3, LLM started/completed 25/25 and
14 native `mcp.message.sent` events.

The denial driver blocked 17 protected routes and correlated audit/OXP/ClickHouse.
Independent agent counters stayed unchanged. CFN/OXP outages failed closed and
the driver restored dependencies.

Evidence lives under ignored `integration-results/noa/`:
`noa-clean-95d8ede2-568a-4138-8868-90bb22b50402/evidence.json` and
`noa-enforcement-7e21d19a-fd16-41f2-baa6-bc8638df8288/evidence.json`.
These runs use both final declarative YAML files, source-built OXP and retained volumes.

Full SHADi negative qualification and its native MCP log-event check remain open.
Earlier retired-overlay/Go-bridge evidence does not qualify the rebuilt demo.

## Limits

Trusted/cooperative white-box components and deterministic Fake CE policies define
this demo's scope. Audit delivery remains best effort. Exact proposal/hash correlation
does not establish authenticated publisher lineage or replay resistance.
Production sandboxing, universal non-bypassability, response-content authorization,
opaque HTTPS interception, CASA qualification and all-pairs A2A remain outside scope.
Profile switches retain shared database volumes.

See the [demo guide](../../demos/docker-compose/noa/README.md),
[SHADi contract](shadi-verifier.md) and [architecture](../architecture.md).
