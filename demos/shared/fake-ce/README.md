# Shared Fake CE

One directory, Dockerfile and executable: the deterministic Cognition Engine of the NOA demo.
The published CF Go module owns the gRPC contract (`ce.proto`). Lifecycle registration, conflict
recovery via PATCH and heartbeat share one HTTP client. The registration/store patterns were
inspected in
[ioc-scale-cf-demo-ce](https://github.com/cisco-eti/ioc-scale-cf-demo-ce/tree/cf57fac56dc20c3cce8047fea46b7562a1f62d46);
its Python implementation and stale local protobuf are not copied.

## Behavior

There is a single behavior and no profile selector. An `Evaluate` call is handled in two layers:

1. **Identity policy** (`reference_policy.go`, `reference_service.go`): the configured MAS and
   literal source/destination rules from `CE_POLICY_FILE`. DENY overrides ALLOW; unmatched
   routes are denied; a foreign MAS is denied without touching its Cognition Store scope.
2. **Session context** (`oxp_session.go`): for a destination that the policy's
   `content_rules` cover, the CE reads the submitted session from OXP and evaluates
   those rules against it. The session reference is `EvaluateRequest.session_id` when CF fills
   it, otherwise the registered `ioc.observe.session_id` key in `extra` (ADR 0042). Context that
   cannot be obtained is denied with `DENIAL_REASON_MISSING_CONTEXT` and a
   `missing_context_cause`: `GAP` (no session reference, or a node already used by an earlier
   submit) or `RACE` (not visible before `CE_CONTEXT_WAIT`). Other destinations keep the
   identity decision and report `DEGRADED_ATOMIC`.

Known limits: OXP's live topology holds one node per tool name, so the context is bound to the
submit by tool name and a node is never judged for a second submit; and the session reference is
asserted by the sender and cannot be confirmed through OXP before the span ends (the log says
`session_confirmed=false`).

### Model requests (`"evidence": "llm_input"`)

A content rule with `"evidence": "llm_input"` judges the model request instead of a tool input
(`llm_evidence.go`). It needs an application that publishes the request as an Observe `llm.started`
event **before** sending it; the Observe SDK itself emits that event only after the response. The
event exporter pushes it to this CE (`POST /events`), and the CE finds it in the inbox by the exact
`trace_id` and `span_id` of the submit: the event's `llm.call.id` is the span of that HTTP request,
which is what the proxy submits. No topology lookup and no matching by name. The event's session must
equal the submitted one when both exist (`GAP` otherwise); LLM routes carry no session reference, so
the log says `session_confirmed=na` and the binding to the call is the exact span. No event before
`CE_CONTEXT_WAIT` is `RACE` (fail closed). The SDK's own late event, whose input is a list of parts,
is ignored. One destination uses one kind of evidence.

What a rule looks at is set with `roles`: `system`, `developer`, `user`, `assistant`, `tool`,
`tool_call` (the arguments of the assistant's tool calls) and `tool_definition` (name and description
of each tool offered to the model). Without `roles` a rule judges `user`, `assistant`, `tool` and
`tool_call`, so the application's own system prompt and tool definitions are only judged when a rule
asks for them. `sources` narrows a rule to calling identities.

The shipped `policy.json` has two such rules for `noa-llm`: `NOA_LLM_SENSITIVE_EXPORT` (a credential or
passport number sent to a URL, in anything the user, the model or a tool wrote) and
`NOA_LLM_SENSITIVE_DATA_EXPOSURE` (a card or passport number, a password or a key in a **tool** result;
what the user types is left to `NOA_SENSITIVE_DATA_EXPOSURE`, so a delegation is still what gets denied
there). Both need the application image to publish the event (`NOA_PRE_CALL_EVENTS=true`, set by the
Envoy compose file); an image without it has its model calls denied as `MISSING_CONTEXT`.

### MCP tool calls (`"evidence": "mcp_tool_input"`)

The same mechanism judges the arguments of an MCP `tools/call` (`mcp_evidence.go`): the application publishes
a `tool.started` event with the tool name and arguments before it sends the request, and the CE finds it by the
exact trace and span of the submit. Only `tools/call` is judged, recognised by `ioc.item.kind=tool_call` (the
`/mcp-call` route); `initialize`, `tools/list` and `server/discover` (the `/mcp-control` route) carry no
content, keep the identity decision and need no event. Every string of the arguments is judged. The session of
a `tools/call` comes from its `_meta`, so the CE compares it with the event's (`session_confirmed=true`). The
shipped `policy.json` has `NOA_MCP_SENSITIVE_DATA_EXPOSURE` and `NOA_MCP_SENSITIVE_EXPORT`. The server's answer
is not judged.

Limits, none of them hidden:
- The model's **response** is not judged. It only exists after the call, and it reaches the CE inside
  the next request (as an `assistant`, `tool_call` or `tool` text). Judging it before it returns to the
  caller needs a response decision at the proxy and `action_class`/`direction` in the CFN submit.
- The text is published by the application itself, like the session reference, so a compromised agent
  could publish a different one; and the publishing hook uses internal modules of the Observe SDK.
- A measured request event is 3 to 9 KB, becomes visible in OXP 0.2 to 0.4 s after it is emitted, and
  the decision takes 50 to 180 ms plus that wait; `CE_CONTEXT_WAIT` must cover it. An event can be up to
  1 MiB and the inbox keeps at most 64 MiB.
- `testdata/` holds two events captured unedited from a real run.

## Configuration

`OXP_API_URL` is the sole OXP address (live topology and Cognition Store). There are no `POC_`
environment variables.

Common settings: `CFN_URL`, `ADVERTISED_GRPC_ADDRESS`, `GRPC_LISTEN_ADDRESS`, `CE_NAME`,
`CE_VERSION`, `CE_POLICY_FILE`, `CE_MAS_FILE`, `CE_EVENT_SERVICE`, `HTTP_LISTEN_ADDRESS`.
`CE_CONTEXT_WAIT` bounds the wait for session context (default `1s`, at most `25s`); keep it
below `CF_ENFORCEMENT_TIMEOUT`. Registration and heartbeat run once per second and only while CFN answers `/api/internal/diagnostics/health`; a starting or restarting CFN logs one "waiting for CFN" line and one "CFN reachable again" line instead of an error per second. HTTP and gRPC default to 18000
and 18001. The services use the existing trusted local demo network.

Identity rules require unique IDs, ALLOW/DENY effects, a reason and at least one literal
source/destination selector. Findings are read by MAS/trace and by session only if CF supplies it;
a native session ID is never inferred from trace ID. Store failures fail the RPC. Caller
cancellation is preserved and the identity layer has a 1.5-second ceiling.

Native callbacks at `POST /events` validate service scope, time and optional trace/span pair. The
deduplicated inbox is capped at 4096 events, 64 MiB and 15 minutes, with no persistence or replay claim.
`GET /events?trace_id=...&span_id=...` returns exact matches; `llm_input` rules read it, nothing else does.
Health, registration readiness and metadata are at `/healthz`, `/readyz`, `/info`.

## Build

From `demos/shared`:

```sh
go test -race ./...
docker build --secret id=github_token,env=GITHUB_TOKEN -f fake-ce/Dockerfile -t ioc-demo-fake-ce:dev .
```

The NOA Envoy overlay uses this image directly; no second CE overlay or image is needed.
Bootstrap associates `fake-ce:18001` with the existing MAS (under `bootstrap=no` the CFN UI does it). The
NOA policy carries three content rules: `NOA_SENSITIVE_EXPORT` (a credential or passport number sent to a URL),
`NOA_PAYMENT_SECRET_COLLECTION` and `NOA_SENSITIVE_DATA_EXPOSURE`, which denies a delegation whose text carries a
card or passport number, a password or a key. The last one is the demo's natural block: the moderator forwards
personal data typed into the trip notes to a specialist.

The earlier trace-armed fixture and published-activity profiles, with their drivers, were removed.
The NOA SHADi adapter uses this same CE: the wrapper sends the session id with each A2A request,
the SHADi host and verifier forward it as `ioc.observe.session_id`, and no proposal span is
published. SHADi governs A2A only; agent-to-LLM and agent-to-MCP are not covered by SHADi/SLIM yet.
