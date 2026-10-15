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
2. **Content of the request** (`oxp_session.go`): for a destination that the policy's `content_rules`
   cover, the CE evaluates those rules against the text of the request. Where the text comes from is the
   rule's `evidence`: the session's tool node in OXP live topology (`tool_input`, the default), or an event
   published before the call and found in the CE inbox by the exact span of the submit (`a2a_message_input`,
   `llm_input`, `mcp_tool_input`, see below). The session
   reference is `EvaluateRequest.session_id` when CF fills it, otherwise the registered
   `ioc.observe.session_id` key in `extra` (ADR 0042). Context that cannot be obtained is denied with
   `DENIAL_REASON_MISSING_CONTEXT` and a `missing_context_cause`: `GAP` (no session reference, a session that
   does not match, or a topology node already used by an earlier submit) or `RACE` (not visible before
   `CE_CONTEXT_WAIT`). Other destinations keep the identity decision and report `DEGRADED_ATOMIC`.

Known limit of the `tool_input` evidence: OXP's live topology holds
one node per tool name, so the context is bound to the submit by tool name, a node is never judged for a
second submit, and the session reference is asserted by the sender and cannot be confirmed before the span
ends (the log says `session_confirmed=false`).

### Evidence published before the call (`a2a_message_input`, `llm_input`, `mcp_tool_input`)

A content rule can judge the request itself instead of a tool node in OXP. The evidence is an Observe runtime
event that must exist **before** the request leaves, and the CE finds it in its inbox (the event exporter pushes
events to `POST /events`) by the exact `trace_id` and `span_id` of the submit. No topology lookup, no matching by
name, no stale-node guard, and requests at the same time are judged each on its own. The session of the event
must equal the submitted one when both exist (`GAP` otherwise), and no event before `CE_CONTEXT_WAIT` is `RACE`
(fail closed). Nothing in this repository emits these events: it is the job of the Observe SDK, the collector and
the exporter, and the CE only consumes them. The SDK change is in Observe SDK 1.0.56
([agntcy/observe#140](https://github.com/agntcy/observe/pull/140)).

**One policy, two evidence profiles.** The shipped `policy.json` serves both ways of reading content, so the identity
rules and the text of each content rule are defined once. `CE_EVIDENCE` selects the profile at startup (default
`topology`; the log line `NOA CE started` shows it):

- `topology`: A2A content is read from the session in OXP (`tool_input`), which needs nothing from the application.
  Rules that exist only for events (LLM and MCP) are not applied.
- `events`: A2A messages, MCP tool calls and model requests are judged from the events the Observe SDK emits before
  the call. The application's image needs Observe SDK 1.0.56 or later; with an older one no event arrives and the CE
  answers `RACE`, which denies.

A rule uses the same evidence in every profile (`"evidence": "llm_input"`) or one per profile
(`"evidence_by_profile": {"topology": "tool_input", "events": "a2a_message_input"}`), and then it only applies in the
profiles it names. The whole file is validated for every profile, so an error in the profile that is not selected is
reported at startup too. In the demo, `NOA_SDK_EVENTS=true` selects `events` for the Envoy adapter.

| Evidence | Event the CE needs | Judged | Tied to the submit by |
|---|---|---|---|
| `a2a_message_input` | `tool.started` with `tool.input` holding the message text | every string of the input | the span of the message's Observe carrier; `tool.call.id` = `messageId` when the submit carries `ioc.observe.message_id` |
| `llm_input` | `llm.started` with `llm.input` holding either the request body (`messages`, `tools`) or the Observe SDK's GenAI messages (a list of `{role, parts}`: text, `tool_call` arguments, `tool_call_response`) | the parts chosen by the rule's `roles` | `llm.call.id` = the span of the HTTP request |
| `mcp_tool_input` | `tool.started` with the tool name and the arguments as `tool.input` | every string of the arguments, only for `ioc.item.kind=tool_call` | the span in the `tools/call` `_meta` traceparent |

What a model-request rule looks at is set with `roles`: `system`, `developer`, `user`, `assistant`, `tool`,
`tool_call` (the arguments of the assistant's tool calls) and `tool_definition` (name and description of each
tool offered to the model). Without `roles` a rule judges `user`, `assistant`, `tool` and `tool_call`, so the
system prompt and the tool definitions are only judged when a rule asks. `sources` narrows a rule to calling
identities. One destination uses one kind of evidence. For MCP, only `tools/call` carries content: `initialize`,
`tools/list` and `server/discover` (`ioc.item.kind=l9_message`) keep the identity decision and need no event.

Before SDK 1.0.56 (measured with 1.0.51) the events did not exist before the call, which is why the default profile
stays `topology`: with a plain LangChain `ChatOpenAI` call the SDK emitted `llm.started` only when the answer arrived,
together with `llm.completed`; with the raw `openai` client it emitted `llm.started` before the call but without the
prompt; an MCP `tools/call` had no client-side event and the server's `tool.started` came after the request arrived;
and an A2A message had an `a2a.message.sent` on its span but without text, while the `tool.started` with the text was
on another span. The `tool_input` evidence has its own limits: OXP holds one node per tool name, so a node is never
judged for a second submit, and the session reference is asserted by the sender (the log says
`session_confirmed=false`).

The Observe SDK change in [agntcy/observe#140](https://github.com/agntcy/observe/pull/140) made the three kinds work
end to end with the sample application unchanged (checked with that branch's SDK over the sample image, and
`demos/docker-compose/noa/verification/sdk_events.py` with `NOA_SDK_EVENTS=true`): LangChain's
`on_chat_model_start` emits `llm.started` with the prompt once the instrumentation has set the request; the A2A
instrumentation emits `tool.started` `a2a_message:<agent>` with the text and the `messageId` next to
`a2a.message.sent`; and the MCP instrumentation emits `tool.started` with the arguments inside the MCP library's own
`MCP send` span, because that library opens the span whose traceparent goes on the wire. With it the `events` profile of the shipped policy judged 11 model requests, 8 MCP tool calls and 3 A2A delegations of a full
conversation, blocked a credential export at the model, and handled eight parallel A2A messages and the MCP
cases each on their own.

The inbox accepts events up to 1 MiB and keeps at most 64 MiB, since a model request carries the whole
conversation. The model's response is not judged: it only exists after the call.
`testdata/` holds events captured unedited from a local run with a hook that is no longer in the tree; they only
fix the shape the CE expects.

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
