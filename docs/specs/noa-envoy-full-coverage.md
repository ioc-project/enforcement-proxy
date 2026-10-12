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
Held-request publication reuses the MAS's initialized Observe tracer and export
pipeline. No per-request provider/exporter is created. The completed proposal is
Fake CE input, not an additional native call lifecycle. SDK flush and OXP visibility
checks run before dispatch within the same decision deadline, without ending or
replacing the active native activity/session.
Envoy receives the absolute deadline as `x-ioc-decision-deadline-ms`, clamps it
to its configured timeout, rejects invalid/expired carriers and strips the header
before upstream forwarding. SHADi carries the same deadline through private host
IPC/authorization. `CF_ENFORCEMENT_TIMEOUT` supplies the NOA decision budget;
normal LLM execution keeps its separate transport timeout.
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

On 2026-10-12 rebuilt NOA uses upstream Observe SDK 1.0.49 for proposal publication;
ClickHouse confirms `ScopeName=ioa.observe.tracer` and the existing MAS service resource.
The normal Envoy run passed with 278 spans, A2A sent/received 3/3,
LLM started/completed 26/26 and 16 native MCP sent events. All 17 denials plus
17 routes during each CFN, OXP API and Envoy outage passed: 68 cases, 34 correlated
block/degraded audits and unchanged independent agent/MCP/LLM destination counters.
Current Envoy evidence: `noa-clean-9d5b5c19-8878-41a5-9227-e7ff0a0c2b37/evidence.json`
and `noa-enforcement-f9da548e-ad98-4c42-afd9-669284125903/evidence.json`.

The separate normal SHADi run passed with 107 spans, all three specialists,
native LLM 26/26 and MCP sent 16, and four exact persisted authorization/reply
pairs linked by authorization-record UUID. SHADi is not the Python SDK A2A wire
transport; its task spans, sender authorization and native telemetry are checked
separately, without fabricating A2A sent/received events. Four denials and all four
routes during each CFN, OXP API and verifier outage passed: 16 cases, eight correlated
authorization audits and unchanged independent destination counters.
SHADi evidence: `noa-clean-9f877b0e-34d7-48b4-9e40-ca47deef38e4/evidence.json`
and `noa-enforcement-f9b20ca9-28da-4da9-81a5-9dfcd8cdd6eb/evidence.json`.

These runs retain existing databases and use the real CF/OXP stack with a deterministic
Fake CE, not CASA qualification. During same-profile API image recreation the retained
UI cached the old API IP; restarting only the UI restored readiness before the successful
normal SHADi run. Durable refresh remains a separate launcher/UI follow-up.

## Limits

Trusted/cooperative white-box components and deterministic Fake CE policies define
this demo's scope. Audit delivery remains best effort. Exact proposal/hash correlation
does not establish authenticated publisher lineage or replay resistance.
Production sandboxing, universal non-bypassability, response-content authorization,
opaque HTTPS interception, CASA qualification and all-pairs A2A remain outside scope.
Profile switches retain shared database volumes.

See the [demo guide](../../demos/docker-compose/noa/README.md),
[SHADi contract](shadi-verifier.md) and [architecture](../architecture.md).
