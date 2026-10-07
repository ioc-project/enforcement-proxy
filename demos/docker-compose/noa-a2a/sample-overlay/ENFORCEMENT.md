# Optional schedule-delegation enforcement

The default sample remains direct A2A/SLIMRPC. The opt-in white-box profile routes
only the moderator's `schedule_agent` tool through AgentBridge:

`moderator → application OTel proposal → OXP visibility → SLIMRPC SendMessage → AgentBridge → CFN → CE reads OXP → allow/block → schedule specialist → moderator`.

Set `A2A_ENFORCE_SCHEDULE=true`, `A2A_SCHEDULE_ENFORCEMENT_URL` to the bridge's
three-part SLIM name, `OXP_API_URL`, `OXP_OTLP_URL`, and `MAS_ID`. The configured
policy destination is `noa-schedule-agent`; the source is the configured
`SLIM_NAMESPACE/SLIM_GROUP/moderator`. `SLIM_SPECIALIST_SECRET` separates the
schedule peer's credentials from the moderator/bridge ingress credentials.
Enforcement rejects in-memory transport rather than bypassing the bridge.

The Python OTel SDK owns the IDs and the exported proposed activity. The existing
transport traceparent is preserved; when absent, the SDK creates a dispatch
context. The activity is a distinct child span, referenced by
`metadata.observe.traceparent`. SLIMRPC envelope metadata carries the outer
traceparent. The serialized proposal uses Go-compatible JSON escaping and a
65,536-byte bound so the CE can correlate it to the actual held message.
Export timeout is three seconds; OXP visibility is checked for up to five seconds
before sending. An unavailable context raises `ContextUnavailable` without
dispatching. These are separate budgets, not a full ADR36 latency qualification.

The `ioc-scaling-enforcement-proxy` repository owns this application overlay,
the runnable `demos/docker-compose/noa-a2a/` Compose profile and E2E verifier in a single PR.
Its Dockerfile applies the overlay to an upstream sample checkout, using a dedicated
SLIM node and a Python 1.4-compatible dependency override (`slim-bindings==1.4.1`,
`slima2a==0.6.1`), leaving this sample's upstream 2.x lockfile unchanged. Do not
assume the upstream 2.x bindings interoperate with a Go/SLIM 1.4 bridge.

`POST /ask` continues to use the real moderator and specialists. `/stats` exposes
the schedule executor's invocation count. With `NOA_QUALIFICATION_ENABLED=true`,
`/qualification/ask` deterministically invokes the same schedule delegation tool,
returning 403 on a blocked delegation and 503 on unavailable context/upstream.
The normal moderator may instead return HTTP 200 with a refusal; inspect final
enforcement audit and execution counts, not that HTTP status alone.

The dedicated proposal exporter is separate from Observe. The demo disables
Observe auto-instrumentation (`OTLP_HTTP_ENDPOINT` empty) to avoid mutation of the
held message after publication. Raw proposed message content is intentionally
exported in this local qualification profile; use only synthetic/public demo
inputs, not credentials or private user data.

The boundary does not cover itinerary/concierge delegations or MCP tool calls.
The sample demo's local tools use fictional train data. The companion CE's
literal `restricted_schedule.txt` deny rule is a test fixture, not semantic
authorization. Local non-MLS compatibility does not establish authentication,
message integrity, bypass resistance or production readiness. AgentBridge
black-box publication is explicitly outside this change.

Overlay regression tests: `make demo-noa-a2a-test` from the proxy repository.
They run in a disposable container so no modified sibling checkout is required.
The qualifier exercises both
deterministic and real-LLM allow/block, OXP/ClickHouse trace/span and exact bytes,
and isolated unavailable OXP/CFN cases with zero specialist executions.
