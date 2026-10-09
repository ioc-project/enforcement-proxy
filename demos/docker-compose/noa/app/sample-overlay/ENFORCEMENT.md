# Optional schedule-delegation enforcement

The upstream sample remains separate. This derived white-box demo governs only
the moderator's `schedule_agent` delegation with either SHADi or Envoy:

`moderator → application OTel proposal → OXP visibility → private sender socket → selected adapter/Go enforcement → CFN → CE reads OXP → allow/block → schedule specialist → moderator`.

Compose sets `A2A_ENFORCE_SCHEDULE=true`, both private socket paths, `OXP_API_URL`,
`OXP_OTLP_URL` and the bootstrapped `MAS_ID`. The policy route is
`noa-moderator` to `noa-schedule-agent`. SHADi trusted hosts authorize through the
Go verifier before direct peer SLIM transport, with no intermediary relay.
Envoy uses private Go socket/HTTP bridges and a configured mTLS filter route.
Enforcement rejects in-memory transport rather than bypassing the selected adapter.

The Python OTel SDK owns the IDs and the exported proposed activity. The existing
transport traceparent is preserved; when absent, the SDK creates a dispatch
context. The activity is a distinct child span, referenced by
`metadata.observe.traceparent`. The selected adapter carries the protected activity
reference. The serialized proposal uses Go-compatible JSON escaping and a
65,536-byte bound so the CE can correlate it to the actual held message.
Export timeout is three seconds; OXP visibility is checked for up to five seconds
before sending. An unavailable context raises `ContextUnavailable` without
dispatching. These are separate budgets, not a full ADR36 latency qualification.

The `ioc-scaling-enforcement-proxy` repository owns this application overlay,
the runnable `demos/docker-compose/noa/` Compose profile and E2E verifier.
Its Dockerfile applies the overlay to an upstream sample checkout, using a dedicated
SLIM node for ungoverned participants and a Python 1.4-compatible dependency override (`slim-bindings==1.4.1`,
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
The MCP tools use fictional train data; MCP and LLM remain ungoverned. The companion CE's
literal `restricted_schedule.txt` deny rule is a test fixture, not semantic
authorization. Local non-MLS compatibility does not establish authentication,
message integrity, bypass resistance or production readiness. AgentBridge
black-box publication is explicitly outside this change.

Overlay regression tests: `make demo name=noa action=test` from the proxy repository.
They run in a disposable container so no modified sibling checkout is required.
The qualifier exercises both
deterministic and real-LLM allow/block, OXP/ClickHouse trace/span and exact bytes,
and isolated unavailable OXP/CFN cases with zero specialist executions.
