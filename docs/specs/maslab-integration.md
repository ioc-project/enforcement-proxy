# MasLab authorization adapter

The experimental adapter accepts reference-only authorization requests from cooperative native MasLab hooks. Existing governance hooks cover delegation and tool requests. Response delivery requires the proposed native response-release hook in [MasLab PR #242](https://github.com/ioc-project/mas-lab/pull/242). The adapter reuses the shared Go mediation core, CFN client and bounded audit queue. It does not forward A2A/MCP traffic, retrieve evidence or claim that an allowed operation executed. [Proposed ADR 0048](../decisions/0048-proposed-maslab-authorization-adapter.md) records the review boundary. This is not a controller-managed deployment flavor or a packaged Python integration.

## Identity configuration

Set `MASLAB_ADAPTER_CONFIG` to a protected JSON file:

```json
{
  "mas_id": "registered-mas-id",
  "identities": [
    {"name": "planner", "id": "registered-planner-id", "certificate_uri": "spiffe://example/planner"},
    {"name": "worker", "id": "registered-worker-id"}
  ],
  "routes": [
    {"source": "planner", "destination": "worker", "kind": "delegation", "transport": "http"}
  ]
}
```

A verified client certificate with exactly one configured SPIFFE URI selects the source. MAS and canonical source/destination IDs come from configuration. Caller-supplied identity headers and unknown JSON fields cannot override them. Each route selects an exact source, destination, kind, protected transport and optional tool name. Delegation and response release support `http`. MCP tools support `http` and the proposed `stdio` profile below. Requests and routes must declare the transport; omitted values are rejected. Supported kinds are `delegation`, `tool` and `release`. Only tool routes have a required `tool` field. A producer authorizing a reply needs its own release route to the intended recipient. Destinations that never call the adapter do not need a client-certificate mapping.

The installer owns ID correctness and certificate custody. The adapter performs no CFN registry discovery. Configuration is immutable for a listener lifetime. Existing adapters retain their controller-managed setup and activation requirements.

## Authorization contract

`POST /evaluate` accepts one JSON object. For example:

```json
{
  "evaluation_id": "d4e00567-bdd5-4429-8946-84fcb4d66ff0",
  "destination": "worker",
  "kind": "delegation",
  "transport": "http",
  "trace_id": "0123456789abcdef0123456789abcdef",
  "span_id": "0123456789abcdef",
  "send_trace_id": "fedcba9876543210fedcba9876543210",
  "send_span_id": "fedcba9876543210",
  "session_id": "conversation-1",
  "decision_deadline_ms": 1893456000000
}
```

Replace the example deadline with the caller's remaining absolute Unix-millisecond deadline. The adapter also applies its configured timeout and reserves part of that budget for returning the decision. Required trace/span pairs are lowercase nonzero hexadecimal and must identify different spans. They may share a trace; reusing a span label in a different trace is also valid. The activity pair identifies evidence already published by the caller; the send pair identifies the authorization exchange separately. `session_id` is optional Observe correlation, not a database selector or proof of evidence integrity. Tool requests additionally require the exact configured `tool` name. Bodies are limited to 16 KiB and concurrent authorizations to 128.

An evaluated request returns HTTP 200 with a correlated decision:

```json
{
  "evaluation_id": "d4e00567-bdd5-4429-8946-84fcb4d66ff0",
  "decision": "allow",
  "authorization_record_id": "458fb7ee-81cd-438d-8f6b-154c732a26e5"
}
```

The other valid decision is `deny`, including when CFN returns BLOCK. Authentication, validation and route failures return non-success status codes without submitting to CFN. Missing/unsupported decisions, deadline expiry and cancellation never allow continuation. Errors do not expose private service diagnostics. The caller must check the response's evaluation ID, its own deadline and cancellation state before releasing the unchanged candidate. No operation retry is implemented.

Only references reach CFN. The adapter registers `ioc.adapter=maslab` and derives `ioc.transport` from the exact admitted route. This is the protected operation’s carrier, independently of the HTTP/mTLS authorization connection. The proposed stdio profile below is restricted to MasLab tool calls; other profiles retain their existing restrictions. `kind` selects the A2A/MCP item classification. The cooperative caller supplies the configured operation transport and canonical destination mapping. It remains responsible for trusted routes, candidate integrity and delivery. The proxy does not verify evidence visibility or candidate integrity itself.

## Running and shutdown

Use the CF connection and audit-delivery settings in [backend/.env.maslab.sample](../../backend/.env.maslab.sample). This endpoint does not consume `MAX_MEDIATED_BODY_BYTES`, `AUDIT_CAPTURE_MAX_BYTES` or `AUDIT_REDACT_PATTERNS`. Its request limit remains 16 KiB and authorization records contain metadata only. `BOUNDARY_ACTIVITY_ENABLED=true` is rejected because proposed-activity publication belongs to the caller. `ENFORCEMENT_FAILURE_POSTURE` must be `fail_closed`. Set `MASLAB_ADAPTER_TLS_CA_FILE`, `MASLAB_ADAPTER_TLS_CERT_FILE` and `MASLAB_ADAPTER_TLS_KEY_FILE` for the private listener. Server TLS requires authenticated client certificates; there is no plaintext listener mode. `MASLAB_ADAPTER_ADDRESS` defaults to `127.0.0.1:8444`. `MASLAB_ADAPTER_TIMEOUT` defaults to 30 seconds, must exceed the CF timeout, and cannot exceed one minute.

The caller’s deadline bounds the hold, and the adapter may shorten it with `MASLAB_ADAPTER_TIMEOUT` and its response reserve. The CF client independently applies `CF_ENFORCEMENT_TIMEOUT`, which defaults to two seconds. Raising the default 30-second adapter timeout alone does not extend a CF decision call. `AUDIT_RPC_TIMEOUT` controls asynchronous delivery and does not extend authorization.

From `backend`, start `go run ./cmd/ioc-maslab-adapter`. The command does not load `.env` files. No listener is started by other adapter commands. `GET /healthz` requires an admitted client certificate and reports listener readiness only, without asserting CFN or evidence-store readiness. SIGINT/SIGTERM cancels active authorizations, closes the listener and disposes of the shared CFN connection and audit delivery.

Tool authorization routes retain the exact admitted name as `<source>-><destination>/tools/call/<tool>`. Delegation and release retain their operation classifications. Authorization records use the existing CFN authorization variant, with adapter-specific semantics defined in the [shared authorization contract](request-log.md#sender-authorization-and-reply-variants). Their correlation is the evaluation ID; `message_id` in that variant also names this evaluation, rather than asserting a native A2A/MCP message ID. Applied outcome and upstream invocation remain unspecified. `authorization_record_id` is a correlation handle, not a committed persistence receipt. Existing best-effort audit semantics apply: enqueue and delivery failures do not change an authorization, and queue overflow or shutdown may lose records. Actual execution and delivery belong to the caller's telemetry.

## Validation boundary

The native Go suites are under `backend/internal/adapters/maslab/tests/`; run `go test ./internal/adapters/maslab/...` from `backend`. They exercise the actual CF client and audit queue with published-contract fixtures, independent destination effects, private TLS identity checks, cancellation, admission and shutdown. Their CFN endpoints are test receivers, not a live CF deployment or semantic policy evaluation. No MasLab installation, Python SDK, Compose stack or model call is required.


## Proposed stdio tool profile

[Proposed ADR 0049](../decisions/0049-proposed-maslab-stdio-tool-transport.md) adds `stdio` for exact MasLab MCP tool routes only. It requires maintainer and CF/CE agreement before merge or adoption. The HTTP adapter remains independently reviewable.

For a configured MCP tool running over stdio, a protected route can declare:

```json
{"source": "worker", "destination": "records", "kind": "tool", "transport": "stdio", "tool": "records_write"}
```

The matching authorization request also declares `kind: tool`, `transport: stdio` and the exact tool name, alongside the existing activity references and deadline. The source identity must have an admitted client certificate. Stdio describes the protected MCP operation, while the authorization connection still uses HTTPS/mTLS. The adapter neither starts the tool process nor receives its business payload.

Registry and adapter tests cover the admitted combination and rejection of missing/mismatched carriers, delegation/release over stdio and other adapter profiles before CF submission. Contract fixtures do not establish deployed CF/CE compatibility.
