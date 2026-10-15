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
deduplicated inbox is capped at 4096 events and 15 minutes, with no persistence or replay claim.
`GET /events?trace_id=...&span_id=...` returns exact matches; the inbox is not used for decisions.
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
