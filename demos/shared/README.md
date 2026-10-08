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
- `compose.yaml`: common CF/OXP/controller/PostgreSQL/Explorer services, shared by both adapters.
- `shadi-host`: sender/receiver demo roles using the reusable trusted host crates
  and SHADi-specific credential/verifier Compose services. A2A travels
  directly between hosts; there is no intermediary enforcement node.
- `hostipc`: bounded Go private-socket and Envoy HTTP/mTLS clients for demo ingress adapters.
- `compose.envoy.yaml`: SRE/NOA HTTP profile with separate private caller/upstream networks,
  the existing Go/Wasm Envoy filter, and reusable Financial certificate setup.
- `qualify_sender.py`: opt-in Financial/SRE/NOA allow/block/outage qualification using
  real CF/OXP, linked sender records or Envoy final records, and independent execution logs.
- `slim/server-config.yaml`: routing for ungoverned NOA participants only.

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
OXP waits for the CF deployment's `oxp-clickhouse-init` job, which adds the session,
agent and application columns after the collector creates its table. Starting only
the collector leaves the OXP session API unusable on a fresh database.

`DEMO_OXP_API_IMAGE` can select an already-pulled published image (prefer a digest);
its GHCR package requires read access. `DEMO_ENV_FILE` selects local demo configuration,
and shell `DEMO_PLATFORM` takes precedence over that file for image builds.
`DEMO_COMPOSE_OVERRIDE` optionally appends a local Compose override, for example to
avoid fixed CF container-name conflicts during isolated qualification. It does not
automatically isolate published ports or external services.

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

## Sender Qualification - 2026-10-08

The migrated demos ran against real CFN/OXP, the deterministic demo CE, the
controller/PostgreSQL journal. Financial, SRE and NOA ingress were qualified
with both direct SHADi-host SLIM transport and the Envoy HTTP/mTLS flavour:

| Demo | Allow | Block / CF unavailable |
|---|---|---|
| SRE, both flavours | 1 execution | 0 executions |
| Financial, both flavours | 3 executions, real LLM answer | 0 executions |
| NOA ingress, both flavours | 1 NOA HTTP invocation, real LLM response | 0 NOA invocations |
| NOA internal A2A | Deterministic and real moderator/schedule delegation | 0 schedule executions; OXP outage also prevents submission |

SHADi allow evidence contains one authorization and one linked reply per
governed execution; Envoy produces one completed mediation record instead.
SRE and NOA keep their Go applications in both flavours. The SHADi egress
containment probe passed; Envoy reports that probe as unavailable, not as a
CF policy denial. Flavour switching retains shared database volumes.

Every governed activity was checked against the exact ClickHouse trace/span pair
and OXP message bytes/hash. Evidence is emitted under `integration-results/` by
the qualification commands, not committed as an alternative source of data.
OXP used `ghcr.io/cisco-eti/oxp/container-images/oxp-api` at digest
`sha256:100a732c49fe5fefadac83dd459491c9515c1c9a2a825db77e3369cba71de25a`.
The NOA sample revision was `10e86d5bd4f20705deadced462100db4f37f6bc6`.
This qualifies these demo scenarios, not production security, receiver enforcement,
native MCP governance or a semantic CASA policy.
