<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC integration

This page explains how the proxy connects to the Internet of Cognition (IoC) platform,
requests decisions and reports what happened. It applies to both Envoy and OpenShell.

## Responsibilities

| Component | Owns | Relationship to the proxy |
|---|---|---|
| **Cognition Fabric (CF)** | Policy, context, Cognition Engine selection and orchestration | Publishes the `ioc.cf.enforcement.v1` contract the proxy consumes |
| **CFN** | The CF node service: `GetDisposition`, `AppendAuditRecord`, audit storage and readback | The synchronous decision RPC peer and asynchronous audit destination |
| **Cognition Engines (CE)** | Decisions over the submitted activity and the context they retrieve | Never called by the proxy; CFN selects an eligible associated CE |
| **SCOPE** | Observability, trajectories and session context | Supplies decision context through CF; applications publish evidence through telemetry ingestion. The proxy has no SCOPE read client |
| **Enforcement Proxy** | Holding the item, calling CF, applying the disposition, sending evidence | This project |

CF's [authoritative enforcement behavior](https://ioc-project.github.io/cognition-fabric/enforcement/#ask-for-a-disposition)
currently selects **one associated, enabled, online CASA CE with an enforcing endpoint**
for each evaluation. This is not a chain of all registered CEs or an aggregation of
their verdicts. CF owns selection and eligibility; the proxy consumes the returned
disposition without implementing that orchestration itself.

The fabric exposes three tiers. **Analytics** reads, **Active** interacts without
enforcement, and **Enforcing** can change execution, which requires an in-path
component. The proxy implements that mechanism and no other tier.

## The disposition loop

```mermaid
sequenceDiagram
    autonumber
    participant S as Source agent
    participant A as Adapter (Envoy / OpenShell)
    participant M as Go mediation core
    participant C as CFN
    participant E as Selected Cognition Engine
    participant D as Destination
    S->>A: A2A message, MCP tools/call or model request
    A->>M: Hold item, resolve configured identities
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

Each adapter covers only its configured, visible HTTP traffic; neither mediates SLIM.

### Decision evidence versus audit

External-reference routes rely on application-owned evidence published to
[SCOPE](https://ioc-project.github.io/scope/) before the decision. The referenced evidence
must be queryable by CF/CE in time for evaluation; trace/span IDs alone do not establish
readiness or completeness. Qualify that evidence path end to end.

The decision request carries references, not message bytes. The proxy does not query
SCOPE or use asynchronous `AppendAuditRecord` as pre-decision ingestion.

## The enforcement contract

`ioc.cf.enforcement.v1.Enforcement/GetDisposition` is a blocking, reference-only call. CF
owns the protobuf and its generated Go module, which the proxy consumes at a pinned
public revision.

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
| `ioc.transport` | `http` | Required on every submit, from every flavor |
| `ioc.item.kind` | `l9_message` \| `tool_call` | Agent-to-agent message versus tool call |
| `ioc.adapter` | `openshell_middleware` | Hosted adapter profile; OpenShell requires `ioc.transport=http` |
| `ioc.observe.event_id` | opaque string | Observe SDK `*.message.sent` event the CE can read from SCOPE |
| `ioc.observe.session_id` | opaque string | Observe SDK session pointer; sender-asserted, never evidence by itself |
| `ioc.observe.message_id`, `ioc.observe.fork_id` | opaque string | Pair sends with receives and group fan-out activity |

## Identity

Canonical MAS, agent, MCP server and provider IDs are **supplied by the deployment** and
propagated by the installation controller to workloads and generated adapter
configuration.
The workspace is always `default`.

- The controller performs no CFN registry read, name/URL resolution or membership check.
- Docker Compose uses a protected installation environment plus an identity YAML/JSON
  artifact; Kubernetes uses protected, labelled identity ConfigMaps.
- Each flavor binds the caller from an authenticated channel — Envoy from the downstream
  certificate URI SAN or a protected local-workload binding, OpenShell from a
  gateway-signed sandbox context —
  never from application headers.
- A declared MCP server's `mcp_server_id` becomes `destination_agent_id`; external model
  providers use their configured canonical ID, with no fallback to the caller.

## Failure posture and deadlines

| Setting | Default | Behavior |
|---|---|---|
| `ENFORCEMENT_FAILURE_POSTURE` | `fail_closed` | Envoy accepts explicit `fail_open` for availability failures; OpenShell requires `fail_closed` and rejects `fail_open` at startup |
| `CF_ENFORCEMENT_TIMEOUT` | `2s` | One budget for connection wait, dial and `GetDisposition`; respects earlier caller deadlines |
| `MAX_MEDIATED_BODY_BYTES` | required | Over-limit items are rejected rather than forwarded unmediated |

The 2s timeout is a configurable development default, not an agreed latency objective.

A CE that holds a call until its verdict is ready needs a larger `CF_ENFORCEMENT_TIMEOUT`. Set it in
the installation env file, so the controller and the containers read the same value. On Docker, it also
sets the admission lease (`max(30s, timeout + 20s)`) and the Envoy route timeout (`240s` plus the lease's
excess over `30s`; the stream idle timeout follows it above Envoy's 5 minute default). A longer lease
means agents keep working longer after the controller stops. OpenShell and Kubernetes keep their 30s
bounds: the OpenShell gateway accepts a middleware timeout of at most `30s`.
Report the `GetDisposition` wait separately from local processing and end-to-end duration.

Envoy's `fail_open` is not a CF allow: it forwards the original request in a recorded
degraded state when a decision is unavailable. It never overrides CF block, invalid
identity/metadata, cancellation or an unsupported disposition. OpenShell permits
continuation only after explicit CF allow.

## Audit evidence

Adapters send final records directly to CFN with `AppendAuditRecord` over the same
protected connection used for decisions, and validate committed receipts.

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

For OpenShell, authorization and supervisor response observations are separate records,
linked by the authorization record ID. Authorization leaves execution unspecified;
response observations do not prove receiver execution or client delivery.

## Trace context

The proxy sends the application's trace ID and span ID to Cognition Fabric, so the
decision can be associated with the correct activity.
Envoy propagates W3C `traceparent`. Neither adapter exports traces to CF's tracing API.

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

## Technical reference

- [Enforcement contract](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-contract.md), including the [metadata key registry](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-contract.md#the-key-registry) and [CF-owned protobuf](https://github.com/ioc-project/cognition-fabric/blob/main/api/enforcement/proto/enforcement/v1/enforcement.proto).
- [Decision and failure outcomes](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-rules.md#dispositions).
- [Application evidence requirements](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/tracing-contract.md#application-scope-evidence-path).
- [CFN audit specification](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/audit-persistence-settings.md).
- [Architecture](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/architecture.md) and [design decisions](reference.md#decisions).
