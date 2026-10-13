# Shared local-demo fixtures

The OXP-enabled overlays exercise a **white-box** profile: the SRE caller and
Financial adapter publish proposed activity with the OTel SDK before interception.
The reusable authorization backend neither publishes content nor queries OXP.

- `fake-ce`: deterministic gRPC Cognition Engine fixture registered through real CFN;
  it keeps HTTP health and registration-status endpoints. With `OXP_API_URL` (Financial/SRE),
  it reads the proposed activity through the OXP session REST API and applies
  explicit deterministic rules to that activity's text. Missing, ambiguous or mismatched
  activity context returns a `MISSING_CONTEXT` denial. The legacy trace-armed fixture is
  selected when OXP is not configured. NOA selects this deterministic mode and
  leaves content evaluation pending.
- `bootstrap/cmd/bootstrap`: creates/reuses the MAS from the selected demo's configuration.
- `compose/compose.yaml`: common CF/OXP/mediation-core/PostgreSQL/Explorer services, shared by both adapters.
- `shadi-host`: sender/receiver demo roles using the reusable trusted host crates
  with credential/verifier services in `compose/compose.shadi.yaml`. A2A travels
  directly between hosts; there is no intermediary enforcement node.
- `hostipc`: bounded Go private-socket and Envoy HTTP/mTLS clients for demo ingress adapters.
- `compose/compose.envoy.yaml`: SRE HTTP profile with separate private caller/upstream networks,
  the existing Go/Wasm Envoy filter, and reusable Financial certificate setup.
- `verification/commands/qualify_sender.py`: opt-in Financial/SRE allow/block/outage qualification using
  real CF/OXP, linked sender records or Envoy final records, and independent execution logs.
- `verification/lib/evidence.py`: reusable HTTP, OXP/ClickHouse activity correlation and
  authorization checks. The single NOA MAS demo owns its scenario-specific verification
  in `../docker-compose/noa/verification/`. Its native-flow driver checks Observe
  execution; its Envoy driver checks exact audits and an isolated destination recorder.
- `envoy/config/prepare.py`: binds deployment values to declarative YAML and provisions
  development credentials; each demo owns its routing topology. Legacy SRE/Financial
  setup helpers remain compatible. Install `envoy/requirements.txt` for host Python tests.

Compose files are overlays selected by `scripts/demos/demo.sh`, not standalone stacks.
Launch through `make demo name=<sre|financial-assistant|noa> adapter=<shadi|envoy>`;
each demo retains its workload-specific Compose files. Shared Go module paths and
build contexts are unchanged by this organization.

## Current NOA qualification, 2026-10-12

NOA builds one upstream `noa-trip-planner-a2a` MAS. Its UI calls the MAS directly.
Envoy uses one internal outbound listener and 16 A2A/MCP/LLM routes. The real
native flow passed with 230 Observe spans; 48 ALLOW/BLOCK/CF-outage cases passed
with independent destination observations and zero journal loss/failure/pending delivery.
Content evaluation remains pending. Those runs preceded the `ioc-mediation-core`
service/image rename; the renamed image has build/unit/configuration validation,
without a subsequent live redeployment. See the
[current guide](../docker-compose/noa/README.md) and
[qualification and limits](../docker-compose/noa/README.md#qualification-and-limits).

The former NOA ingress branch of the shared qualifier has been removed. The dated
qualification results below describe historical runs, not verification of the
new consolidated NOA profile.

## Unified NOA qualification — 2026-10-09

These are historical runs of the retired overlay. For the rebuilt upstream-source
MAS and 16-route Envoy qualification, use the
[current NOA guide](../docker-compose/noa/README.md) and
[qualification and limits](../docker-compose/noa/README.md#qualification-and-limits).

Both SHADi and Envoy ran the consolidated NOA MAS against real CF/OXP and the
configured LLM, with MCP-backed specialists. Controlled delegation and real
moderator delegation each passed allow/block: allow executed the schedule agent,
block executed it zero times. The verifier checked exact OXP/ClickHouse activity
references and bytes against authorization or final mediation records respectively.
Isolated OXP and CF failures each returned 503 with zero schedule executions;
the fault driver restored normal configuration after both profiles.

These runs reused local CF/OXP database volumes; they are not a fresh-database
installation qualification. UI and Explorer readiness/configuration were checked,
not browser interaction automation. MCP/LLM remain outside enforcement coverage.
Evidence is under `integration-results/noa/`. The Envoy boot exposed an unsafe
in-place plugin copy; atomic replacement was regression-tested and the complete
Envoy launcher boot plus live qualification passed with the corrected image.

The same cases subsequently passed for both adapters with source-built OXP:
`oxp-lib` branch `feat-complete-docker-pipeline`, commit
`fcc94bea8dc600879c4bf75dc64315b8546b49f3`, using the CF deployment build contract.
The ARM64 runtime was `oxp-api:local`, image
`sha256:765c397b3fa7a4272eda1a9b3677dda25d8edda860208099fbafd16b1882a384`.
Artifactory credentials were passed as BuildKit secrets; none of their variables
were present in the OXP runtime container. Source-build evidence runs are
`noa-9f978ab4-38d2-4d63-ab01-a0a38415cb0e` (SHADi),
`noa-49e27baa-a1c1-4319-bc29-a733e255be15` (Envoy), and
`fail-closed-9dec5954-ffaf-407d-b3b6-091e92892e48` /
`fail-closed-9d20a9ab-e3b8-4efa-a03e-53315db62619` respectively.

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

## Activity publication for SRE and Financial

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

By default the launcher builds `oxp-api:local` from sibling `oxp-lib` using the CF
deployment Compose. Shared build-only credentials live in the ignored CF
`.env.build`, not its runtime `.env`; start from [.env.build.example](.env.build.example).
`DEMO_BUILD_ENV_FILE` can override that path. The launcher reads literal assignments
without executing the file and exposes credentials only to the OXP build subprocess.
`DEMO_OXP_API_IMAGE` can explicitly select a published image instead (prefer a digest);
that path skips local OXP building. For a non-native image set
`DEMO_OXP_API_PLATFORM` explicitly, e.g. `linux/amd64` for the historical pinned image.
Its GHCR package requires read access. `DEMO_ENV_FILE` selects local demo configuration,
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
or visibility prevents submission. The demos use the existing mediation-core/PostgreSQL
audit path, not a separate SQLite aggregator. SHADi LLM/MCP calls remain ungoverned;
NOA Envoy mediates configured A2A/LLM/MCP requests and records final outcomes;
its MAS uses native Observe without this proposal publisher. The SRE/Financial publisher attributes
and hashes are not authenticated authorization lineage or protection against a compromised
publisher. The policy checks neither catalogue integrity nor LLM selection, and does not
qualify CASA or production authorization.

## Sender Qualification - 2026-10-08

This section records historical profiles, including the removed NOA ingress path.
Use the current NOA section above for its source topology and permitted claims.

The migrated demos ran against real CFN/OXP, the deterministic demo CE, the
mediation-core/PostgreSQL journal. Financial, SRE and NOA ingress were qualified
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
