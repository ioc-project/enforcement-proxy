<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC integration

This page is the technical summary of how the proxy integrates with the Internet of
Cognition (IoC) platform. It applies to all three documented flavors. The canonical sources are the
[enforcement contract](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-contract.md),
the [CFN audit specification](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/audit-persistence-settings.md)
and the [architecture](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/architecture.md).

## Responsibilities

| Component | Owns | Relationship to the proxy |
|---|---|---|
| **Cognition Fabric (CF)** | Policy, context, Cognition Engine selection and orchestration | Publishes the `ioc.cf.enforcement.v1` contract the proxy consumes |
| **CFN** | The CF node service: `GetDisposition`, `AppendAuditRecord`, audit storage and readback | The decision RPC peer; optional Envoy boundary publication also depends on an OTLP Collector before this call |
| **Cognition Engines (CE)** | Decisions over the submitted activity and the context they retrieve | Never called by the proxy; CF selects, orders and aggregates them |
| **SCOPE** (formerly OXP) | Observability, trajectories and session context | CEs read it; applications or configured Envoy boundary publishers supply evidence through telemetry ingestion. The proxy has no SCOPE read client |
| **Enforcement Proxy** | Holding the item, calling CF, applying the disposition, sending evidence | This project |

The fabric exposes three tiers. **Analytics** reads, **Active** interacts without
enforcement, and **Enforcing** can change execution, which requires an in-path
component. The proxy implements that mechanism and no other tier.

## The disposition loop

```mermaid
sequenceDiagram
    autonumber
    participant S as Source agent
    participant A as Adapter (Envoy / OpenShell / SHADi sender)
    participant M as Go mediation core
    participant O as OTLP Collector (optional Envoy boundary profile)
    participant C as CFN
    participant E as Cognition Engine(s)
    participant D as Destination
    S->>A: A2A message, MCP tools/call or model request
    A->>M: Hold item, resolve configured identities
    opt Envoy boundary publication
        M->>O: Publish proposed activity within export budget
        O-->>M: Accepted (required before CF evaluation)
    end
    M->>C: GetDisposition(mas, source, destination, trace, span, extra)
    C->>E: Evaluate (CF-selected)
    E-->>C: Verdict
    C-->>M: Disposition: allow | block
    alt allow
        M-->>A: Forward unchanged
        A->>D: Original request
    else CF unavailable/timeout with explicit Envoy fail_open
        M-->>A: Forward degraded (after local validation)
        A->>D: Original request
    else block, fail-closed failure or unsupported action
        M-->>A: Deny
        A-->>S: Adapter-specific denial/error response
    end
    M--)C: AppendAuditRecord (async, bounded volatile queue)
```

1. The adapter selects a configured, visible item and holds it before upstream execution.
2. The core submits identifiers and trace references to CF. Message bytes are captured
   locally for audit; they are **not** sent in the decision request.
3. CF returns a disposition within the configured deadline; CE work happens inside it.
4. The adapter forwards unchanged on `allow`, denies on `block`, and applies the static
   failure posture when CF fails. Unsupported actions fail explicitly.
5. The final record is queued asynchronously for CFN. Audit delivery never gates enforcement.

Each adapter covers only its supported traffic. [SHADi](flavors/shadi.md) gates A2A sends
at the trusted host; native MCP uses a separate experimental sender. It has no external
receiver authorization gate, and neither verifier intercepts arbitrary model HTTP calls.

### Decision evidence versus audit

External-reference routes rely on application-owned evidence published before the
decision. Optional Envoy **boundary** routes instead publish a completed proposed-activity
span through OTLP/HTTP before `GetDisposition`. That Collector is an additional
synchronous dependency, with bounded export and total hold budgets. Under the default
fail-closed posture, publication failure denies the call without consulting CF. Explicit
Envoy fail-open can degrade on export unavailability, but not invalid evidence.

Collector acceptance is not proof that the CE can already query sufficient evidence in
SCOPE; that must be qualified end to end. Neither path sends message bytes in
`GetDisposition.extra`, queries SCOPE from the proxy, or uses asynchronous
`AppendAuditRecord` as pre-decision ingestion. See the
[evidence contract](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/tracing-contract.md#application-scope-evidence-path).

## The enforcement contract

`ioc.cf.enforcement.v1.Enforcement/GetDisposition` is a blocking, reference-only call. CF
owns the [protobuf](https://github.com/ioc-project/cognition-fabric/blob/main/api/enforcement/proto/enforcement/v1/enforcement.proto)
and its generated Go module, which the proxy consumes at a pinned public revision.

| Request field | Meaning |
|---|---|
| `payload.mas_id` | Canonical identity of the multi-agent system |
| `payload.source_agent_id` | Canonical identity of the sending agent |
| `payload.destination_agent_id` | Intended destination: agent, MCP server or external provider ID |
| `payload.trace_id` / `payload.span_id` | Application OpenTelemetry activity reference, so a CE can locate context |
| `extra` | Flat string metadata from the registered key set; never message content |

CFN requires all five payload fields. The response carries `action`; only **allow** and
**block** are executable. `modify`/inject and unknown actions fail explicitly. The response
has no reason or deciding-CE identity, and the proxy does not invent one.

### Registered metadata

Producers send only allocated keys and CEs ignore keys they do not recognize. The client
rejects unregistered keys and malformed values before the RPC.

| Key | Values | Purpose |
|---|---|---|
| `ioc.transport` | `http` \| `slim` | Required on every submit, from every flavor |
| `ioc.item.kind` | `l9_message` \| `tool_call` | Agent-to-agent message versus tool call |
| `ioc.adapter` | `openshell_middleware` \| `shadi_verifier` | Hosted adapter profile; OpenShell requires `ioc.transport=http` |
| `ioc.observe.event_id` | opaque string | Observe SDK `*.message.sent` event the CE can read from SCOPE |
| `ioc.observe.session_id` | opaque string | Observe SDK session pointer; sender-asserted, never evidence by itself |
| `ioc.observe.message_id`, `ioc.observe.fork_id` | opaque string | Pair sends with receives and group fan-out activity |

The full registry, including SLIM and L9 keys, is in the
[key registry](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-contract.md#the-key-registry).

## Identity

Canonical MAS, agent, MCP server and provider IDs are **supplied by the deployment** and
propagated by the installation controller to workloads and generated adapter
configuration ([ADR 0044](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md)).
The workspace is always `default`.

- The controller performs no CFN registry read, name/URL resolution or membership check.
- Docker Compose uses a protected installation environment plus an identity YAML/JSON
  artifact; Kubernetes uses protected, labelled identity ConfigMaps.
- Each flavor binds the caller from an authenticated channel — Envoy from the downstream
  certificate URI SAN or a protected local-workload binding, OpenShell from a
  gateway-signed sandbox context, SHADi from the trusted host's mTLS certificate —
  never from application headers.
- A declared MCP server's `mcp_server_id` becomes `destination_agent_id`; external model
  providers use their configured canonical ID, with no fallback to the caller.

## Failure posture and deadlines

| Setting | Default | Behavior |
|---|---|---|
| `ENFORCEMENT_FAILURE_POSTURE` | `fail_closed` | Envoy accepts explicit `fail_open` for availability failures; OpenShell and SHADi require `fail_closed` and reject `fail_open` at startup |
| `CF_ENFORCEMENT_TIMEOUT` | `2s` | One budget for connection wait, dial and `GetDisposition`; respects earlier caller deadlines |
| `MAX_MEDIATED_BODY_BYTES` | required | Over-limit items are rejected rather than forwarded unmediated |

The 2s timeout is a configurable development default, not an agreed latency objective.
Report the `GetDisposition` wait separately from local processing and end-to-end duration.

Envoy's `fail_open` is not a CF allow: it forwards the original request in a recorded
degraded state when a decision is unavailable. It never overrides CF block, invalid
identity/metadata, cancellation or an unsupported disposition. OpenShell and SHADi permit
continuation only after explicit CF allow. See the
[outcome matrix](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-rules.md#dispositions).

## Audit evidence

Adapters send final records directly to CFN with `AppendAuditRecord` over the same
protected connection used for decisions, and validate committed receipts
([ADR 0047](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0047-cfn-only-audit-without-proxy-persistence.md)).

| Setting | Default | Behavior |
|---|---|---|
| `AUDIT_QUEUE_CAPACITY` | `256` | Bounded volatile queue; retries transient failures |
| `AUDIT_RPC_TIMEOUT` | `2s` | Per-append deadline |
| `AUDIT_CAPTURE_MAX_BYTES` | required | Captured bytes per item, bounded by the CF capture limit |
| `AUDIT_REDACT_PATTERNS` | required | JSON array of redaction patterns; use `[]` for none |

A record describes the observed item, the submitted references, the returned disposition,
the applied outcome and the upstream state. **Delivery is best effort**: queue overflow,
permanent rejection and restarts can lose records, including blocks. The proxy has no
database, UI, BFF or local readback API; CFN owns persistence and read access.

For SHADi, authorization and sender application/reply observations are separate records,
linked by the authorization record ID. Authorization alone leaves execution unspecified;
a later host observation can report whether transport was attempted or a reply received.
It does not invent receiver enforcement or prove successful remote business execution.

## Trace context

The decision request carries the application's `(trace_id, span_id)` activity pair
([ADR 0036](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0036-cfn-enforcement-contract-v1.md)).
The Envoy composition propagates W3C `traceparent`. The CF tracing contract
(`ioc.cf.tracing.v1`) is deferred, so no flavor exports traces to CF's tracing API.
SHADi retains the active send span separately from the protected activity pair, alongside
evaluation/message IDs; the reusable verifier does not publish application content.

## Connecting to CFN

| Variable | Purpose |
|---|---|
| `CF_ENFORCEMENT_ADDRESS` | CFN enforcement gRPC endpoint (required) |
| `CF_ENFORCEMENT_TLS_CA_FILE` | Private CA bundle; system trust is the default |
| `CF_ENFORCEMENT_TLS_CERT_FILE`, `CF_ENFORCEMENT_TLS_KEY_FILE` | Client certificate for mutual TLS |
| `CF_ENFORCEMENT_TLS_SERVER_NAME` | Server name override for certificate verification |
| `CF_ENFORCEMENT_ALLOW_PLAINTEXT` | Plaintext for disclosed local fixtures only, such as the demo stack |

Credential files must be readable inside the adapter workload; setting a host path alone
does not provision them.
