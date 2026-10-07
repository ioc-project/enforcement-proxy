# Shared local-demo fixtures

The OXP-enabled overlays exercise a **white-box** profile: the SRE caller and
Financial adapter publish proposed activity with the OTel SDK before interception.
The reusable authorization backend neither publishes content nor queries OXP.

- `fake-ce`: deterministic gRPC Cognition Engine fixture registered through real CFN;
  it keeps HTTP health and registration-status endpoints. With `OXP_API_URL` (set by both
  demo overlays), it reads the proposed activity through the OXP session REST API and applies
  explicit deterministic rules to that activity's text. Missing, ambiguous or mismatched
  activity context returns a `MISSING_CONTEXT` denial. The legacy trace-armed fixture is
  retained only when OXP is not configured; it is not used by the overlays.
- `bootstrap`: creates/reuses the demo MAS and associates the fixture.
- `shadi-host`: sender/receiver demo roles using the reusable trusted host crates,
  credential setup and common CF/controller/Explorer Compose services. A2A travels
  directly between hosts; there is no intermediary enforcement node.
- `hostipc`: bounded private-socket client for demo ingress adapters.
- `qualify_sender.py`: opt-in Financial/SRE allow/block/outage qualification using
  real CF/OXP, linked audit records and independent protected-execution logs.
- `slim/server-config.yaml`: retained for ungoverned NOA participants and legacy tests.

The fixture consumes the same published CFN module as the backend and logs both
`trace_id` and `span_id` received through CE `EvaluateRequest` (span field 18).
Its unit tests check span delivery and per-activity context selection. Live OXP evidence
availability must be verified separately.
Heartbeat runs every second, below the deployment's three-second CE offline threshold.

These Go programs have no dependency on backend or a local CF source checkout.
The publisher uses the OTel SDK. These are integration fixtures, not a production semantic CE.
Demo `verify` commands check exact published activities and authorization/execution
evidence. Running the controlled CF-contract fixture is not real CF/OXP qualification.
The acceptance requirements are in [ADR 0034](../../docs/decisions/0034-demo-profiles-and-permitted-claims.md).

`oxp/` is the shared Go OTel SDK instrumenter and REST client. `Tracer.Start` with the SDK's
default ID generator creates each proposed activity span. A parent `traceparent` preserves
the parent trace and produces a new child span; an activity's span ID is never forced.
The standard OTel OTLP/HTTP exporter exports the actual completed SDK span and the outgoing
A2A message as a completed **proposed** activity through OTLP/HTTP, not an executed action.
The same activity pair is carried in `metadata.observe.traceparent` and SLIM metadata.
Publication waits up to three seconds for OXP read visibility before sending to the proxy;
this readiness time is additional to the proxy's existing decision budget. The CE then reads
OXP during its CFN invocation. No post-execution observation substitutes for that read.

These overlays point OXP at the deployment collector's existing `default` ClickHouse database
and disable API response caching so new activities in an existing session are readable.
The demo explicitly associates `session.id` with the trace ID; this does not equate a SLIM
session with an OXP session. The current API omits the raw DB `TraceId`: the client verifies
the explicit trace attribute, span ID and MAS/source/destination scope, while live acceptance
must independently verify the real ClickHouse pair and compare the API/DB message bytes.
Sender authorization has no request-body capture to compare; the OXP publisher
owns those bytes. It reads at most 500 spans and fails closed if the activity
is absent; it does not infer context from another span in the same trace.

Every proposed activity is sampled with the explicit OTel `AlwaysSample` demo configuration. Failed export
or visibility prevents submission. The demos use the existing controller/PostgreSQL
audit path, not a separate SQLite aggregator. LLM and MCP calls are ungoverned and
are not reported as sender authorization records. These publisher attributes
and hashes are not authenticated authorization lineage or protection against a compromised
publisher. The policy checks neither catalogue integrity nor LLM selection, and does not
qualify CASA or production authorization.
