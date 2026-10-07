# Shared local-demo fixtures

See [Hosted demo validation](VALIDATION.md) for the latest local adapter matrix,
execution evidence and limits.

The OXP-enabled overlays exercise a **white-box** profile: the SRE caller and
Financial adapter publish proposed activity with the OTel SDK before interception.
AgentBridge backend-owned publication for a black-box profile is not implemented here.

- `fake-ce`: deterministic gRPC Cognition Engine fixture registered through real CFN;
  it keeps HTTP health and registration-status endpoints. With `OXP_API_URL` (set by both
  demo overlays), it reads the proposed activity through the OXP session REST API and applies
  explicit deterministic rules to that activity's text. Missing, ambiguous or mismatched
  activity context returns a `MISSING_CONTEXT` denial. The legacy trace-armed fixture is
  retained only when OXP is not configured; it is not used by the overlays.
- `bootstrap`: creates/reuses the demo MAS and associates the fixture.
- `slim/server-config.yaml`: shared node configuration for demo SLIM participants.

The fixture consumes the same published CFN module as the backend and logs both
`trace_id` and `span_id` received through CE `EvaluateRequest` (span field 18).
Its unit tests check span delivery and per-activity context selection. Live OXP evidence
availability must be verified separately.
Heartbeat runs every second, below the deployment's three-second CE offline threshold.

These Go programs have no dependency on backend or a local CF source checkout.
The publisher uses the OTel SDK. They are integration fixtures, not a semantic CE.
`hosted_verify.py` runs bounded live business-flow qualification for SRE, NOA
ingress (both adapters) and NOA schedule delegation (SHADi only); it checks
independent execution counts, durable audit, exact OXP/ClickHouse activity binding,
identity negatives, concurrent workflows and dependency outage/recovery.
This is not a production release or semantic CE qualification.
The acceptance requirements are in [ADR 0034](../../docs/decisions/0034-demo-profiles-and-permitted-claims.md).

`hosted_activity.py` is the current trusted-host Python SDK publisher for the
hosted business demos, including the SRE/NOA HTTP flavours. Canonical payloads
are capped at 65,536 UTF-8 bytes. Hook HTTP JSON is separately capped at 524,288
bytes because its escaped L9 display/metadata is larger; hook captures allow
73,728 bytes for the display wrapper. HTTP Envoy payload/capture limits remain
65,536 bytes. None of these settings make the backend a publisher or OXP reader.

`oxp/` is the retained shared Go OTel SDK instrumenter and REST client, including
the REST lookup used by the demo CE. The old native relay fixtures are removed;
hosted business publication uses the Python SDK above. `Tracer.Start` with the SDK's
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
must independently verify the real ClickHouse pair and compare the stored message with the
proxy's untruncated submitted form. It reads at most 500 spans and fails closed if the activity
is absent; it does not infer context from another span in the same trace.

Every proposed activity is sampled with the explicit OTel `AlwaysSample` demo configuration. Failed export
or visibility prevents submission. Existing Financial worker observations still go to the
local SQLite aggregator; they are not complete OXP LLM/tool evidence. These publisher attributes
and hashes are not authenticated authorization lineage or protection against a compromised
publisher. The policy checks neither catalogue integrity nor LLM selection, and does not
qualify CASA or production authorization.
