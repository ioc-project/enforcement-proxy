# Spec — Legacy MCP mediation over native SLIM

Native-MCP relay enforcement is retired from the replacement AgentBridge flavor by
[ADR 0039](../decisions/0039-shadi-sender-verifier-replaces-slim-relay.md).
This document describes the retained legacy implementation/tests pending replacement
qualification and cleanup. Demo MCP operations remain functional but ungoverned;
the [SHADi sender verifier](shadi-verifier.md) governs A2A only. Nothing here grants
the sender verifier MCP coverage or changes Envoy's HTTP route semantics.

The AgentBridge MCP profile uses JSON-RPC messages directly in point-to-point SLIM
sessions. It does **not** use SLIMRPC's service/method framing. On 2026-09-18 the
implementation scope was explicitly selected as upstream-compatible native MCP
over SLIM after inspecting the available APIs. A2A remains on SLIMRPC. Earlier
combined “A2A/MCP over SLIMRPC” wording is not a wire-compatibility claim.

## Upstream basis

- Go bindings remain pinned to `github.com/agntcy/slim-bindings-go v1.4.0`.
- [slim-mcp Python](https://github.com/agntcy/slim-mcp-python/tree/a0c83eaf3057152e183a6ebafee9f4fb92b404cc)
  declares package 0.2.3, `slim-bindings~=1.4` and `mcp==1.26.0`. Its client/server
  exchange UTF-8 JSON-RPC through native session `publish`/`get_message`, not SLIMRPC.
- [slim-mcp Rust](https://github.com/agntcy/slim-mcp-rust/tree/196eb492b8705db1b482301dc1ddd5582947358d)
  likewise uses native messages. That checkout targets SLIM 2 / rmcp 3.1.1;
  it was inspected, not used as an interoperability proof for the pinned Go runtime.
- MCP permits [custom transports](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports).
  The denial follows MCP's [tool error result](https://modelcontextprotocol.io/specification/2025-11-25/server/tools).

## Supported profile

Set `AGENTBRIDGE_PROTOCOL=mcp` (default: `a2a`). The fixed operator route, single
SLIM connection, distinct ingress/egress identities and credentials, body/capture limits, request timeout,
CF client, failure posture and asynchronous audit journal are shared with A2A.
Each accepted caller-side session owns a distinct, lazily opened destination
session. Requests are processed sequentially within a session; there are at most
64 concurrent ingress sessions. Caller metadata cannot select a destination.

| MCP method | Behavior | CF/audit mediation item |
|---|---|---|
| `initialize` | Forward unchanged; validate upstream negotiation | No |
| `notifications/initialized` | Forward once after successful initialization; no response | No |
| `ping` | Forward unchanged | No |
| `tools/list` | Forward unchanged after initialization, including cursor | No |
| `tools/call` | Synchronous tool invocation; gate before forwarding | Yes |

Negotiated versions: `2025-03-26`, `2025-06-18`, `2025-11-25`. The client must
advertise empty capabilities; the server must advertise tools only, with
`listChanged` absent/false. Empty server `experimental: {}` is accepted, as emitted
by Python SDK 1.26.0. Additional capabilities are rejected rather than silently
rewriting the upstream initialization response. Tool definitions requiring task
execution are rejected. Tool schema/argument validation remains server-owned.

Requests and accepted upstream responses retain their original bytes, including
IDs, arguments and `_meta`. JSON-RPC IDs are strings or integer literals, preserved
without floating-point conversion. Batches, duplicate JSON keys, noncanonical
envelope field names, invalid UTF-8 and nesting beyond 128 are rejected.

Resources, prompts, subscriptions, completion, logging, tasks, progress, sampling,
elicitation, server-initiated requests and cancellation notifications are outside
this synchronous profile. Unsupported requests receive `-32601`; invalid parameters
receive `-32602`. Unsupported notifications terminate the session without a JSON-RPC
response, as notifications must not receive replies. This is not general MCP coverage.

## Enforcement and evidence

Only `tools/call` is submitted to the published, reference-only CF contract. It
carries `ioc.transport=slim`, `ioc.item.kind=tool_call`, configured physical source
and destination, and the actual caller-side session ID. No tool name, arguments or
message body is added to CF `extra`. Optional operator-owned CF agent IDs remain
separate from physical SLIM addresses. This proves metadata-based decisions, not
content-aware authorization.

- Allow forwards the exact request once; no adapter-level execution retry.
- Block returns a matching-ID `result` with `isError: true` and text
  `blocked by enforcement`. The destination is not called.
- CF failure follows `ENFORCEMENT_FAILURE_POSTURE`: fail-closed returns JSON-RPC `-32603`
  `enforcement unavailable`; explicit fail-open forwards unchanged. Both record
  `degraded` with the core's posture/trigger, not an invented CF block.
- Modify/inject/unknown dispositions return `-32603` with an unsupported message;
  no upstream call occurs, including under fail-open.
- Upstream timeout, identity mismatch, oversize or malformed response returns a
  sanitized error when possible and closes both sessions. Late responses cannot
  be reused for a later invocation. Cancellation stops new upstream invocation;
  it does not claim rollback of an already executed remote tool.

Every mediated tool call enqueues one final audit record, with `protocol=mcp`,
`route=tools/call`, `item_kind=mcp.tool_call`, bounded/redacted capture and observed
upstream state. This is finalized at adapter completion, before native reply
delivery; it does not prove caller receipt. Audit failure does not alter enforcement.
Lifecycle, discovery and rejected pre-mediation input have no CF disposition/audit
item. W3C trace context in SLIM metadata is preserved or generated; only trace
metadata is propagated. For CF, `params._meta.traceparent` takes precedence over the transport
context; both OTel IDs are preserved. A malformed supplied carrier rejects the call before CF.
MCP IDs are not trace IDs. There is no trace export.

## Limits and identity

`MAX_MEDIATED_BODY_BYTES` bounds accepted requests and responses, not the native
library's allocation before delivering a complete SLIM message. The 128-level JSON
limit bounds parsing recursion. `AGENTBRIDGE_REQUEST_TIMEOUT` also bounds idle
session lifetime. Native reads and completion waits poll cancellation at 100ms.
Session handles and completion handles are released on teardown; egress state is
never shared between caller sessions. The native library may buffer queued messages;
this is not a proven process-memory or production concurrency budget.

Native source name and nonempty authenticated identity are checked on every incoming
message and every upstream response. The separate shared secrets authenticate route
principals, not individual holders of a shared credential. MLS is required by default
on both legs. The upstream Python 0.2.3 helper explicitly creates **non-MLS** sessions;
its interoperability run requires the local opt-in `SLIM_REQUIRE_MLS=false`.
Source checks still apply in this MCP mode. Network MLS, admission/bypass resistance,
production CF/CE integration and Kubernetes qualification remain open.

## Verification and reproduction

2026-09-18 evidence: Go 1.26.5, darwin/arm64; native Go bindings 1.4.0. Unit tests
cover allow/block, outages/fail-open, unsupported dispositions, exact bytes/IDs,
metadata, cancellation, audit failure/capture, malformed input/results and parser
ambiguity. Native in-process tests cover separate credentials, session isolation,
allow/block/outage and both MLS/non-MLS sessions. These are not MLS network proof.

The opt-in Python SDK test uses one SLIM 1.4.0 routing-node container,
the Go runtime connection setup, and real Python client/server processes with
`slim-mcp==0.2.3`, `slim-bindings==1.4.0`, `mcp==1.26.0`. It passed allow, block,
CF fail-closed and explicit fail-open. Independent server execution counts and
the local audit sink were checked. CF and journal are test doubles: this does not
establish production CF/CE behavior, journal RPC/Postgres delivery or zero journal
drops under production load. Native shutdown emitted subscription-table warnings;
no test timeout or failed assertion accompanied them.

Run `make agentbridge-test` for the default native tests. For network interoperability,
provision one local SLIM 1.4.0 node and a Python venv
with the pinned packages, then run from `backend/` (alone, as the runtime owns the
process-global native service):

```sh
MCP_INTEROP_PYTHON=/absolute/path/to/venv/bin/python \
MCP_SLIM_URL=http://127.0.0.1:46357 \
go test -tags slim ./internal/agentbridge/slim -run '^TestMCPPythonInterop$' -count=1 -v -timeout 50s
```

Repeat with `MCP_INTEROP_FAIL_OPEN=true` to test the open posture. Without the
Python environment variable the test explicitly skips. Fixtures live under
`backend/internal/agentbridge/slim/testdata/`; no demo is required.
