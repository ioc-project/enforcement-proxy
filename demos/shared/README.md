# Shared local-demo fixtures

The NOA demo (Envoy or SHADi adapter) sends references only: trace/span plus the registered
`ioc.observe.session_id` key (ADR 0042). No demo component publishes content to OXP, and the
reusable authorization backend neither publishes content nor queries OXP; only the Fake CE does.

- `fake-ce`: deterministic gRPC Cognition Engine of the NOA demo, registered through real CFN. It
  applies an identity policy, then reads the submitted session's context from OXP; context it
  cannot obtain is a `MISSING_CONTEXT` denial. The earlier trace-armed and published-activity
  profiles were removed. Both NOA adapters use this one CE (SHADi covers A2A only). See its README.
- `bootstrap/cmd/bootstrap`: creates/reuses the MAS from the selected demo's configuration, registers its
  `agents` (adding any the MAS lacks, keeping the rest) and associates the Fake CE.
- `compose/compose.yaml`: common CF/OXP/mediation-core/PostgreSQL/Explorer services, shared by both adapters.
- `shadi-host`: sender/receiver demo roles using the reusable trusted host crates
  with credential/verifier services in `compose/compose.shadi.yaml`. A2A travels
  directly between hosts; there is no intermediary enforcement node.
- `verification/lib/evidence.py`: reusable HTTP and OXP/ClickHouse evidence helpers. The single NOA MAS demo owns its scenario-specific verification
  in `../docker-compose/noa/verification/`. Its native-flow driver checks Observe
  execution; its Envoy driver checks exact audits and an isolated destination recorder.
- `envoy/config/prepare.py`: binds deployment values to declarative YAML and provisions
  development credentials; each demo owns its routing topology. Install `envoy/requirements.txt` for host Python tests.

Compose files are overlays selected by `scripts/demos/demo.sh`, not standalone stacks.
Launch through `make demo name=noa adapter=<shadi|envoy>`;
each demo retains its workload-specific Compose files. Shared Go module paths and
build contexts are unchanged by this organization.

## Current NOA qualification, 2026-10-12

NOA builds one upstream `noa-trip-planner-a2a` MAS. Its UI calls the MAS directly.
Envoy uses one internal outbound listener and 16 A2A/MCP/LLM routes. The real
native flow passed with 230 Observe spans; 48 ALLOW/BLOCK/CF-outage cases passed
with independent destination observations and zero journal loss/failure/pending delivery.
Those runs preceded the `ioc-mediation-core`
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

## OXP and CFN in the local stack

These overlays point OXP at the deployment collector's existing `default` ClickHouse database
and disable API response caching so new activities in an existing session are readable.
OXP waits for the CF deployment's `oxp-clickhouse-init` job, which adds the session,
agent and application columns after the collector creates its table. Starting only
the collector leaves the OXP session API unusable on a fresh database.

OXP is not built or overridden here: it comes from the CF deployment's Compose and its `.env`
(`OXP_API_IMAGE` selects another image). For OXP to reach the CF database, that `.env` needs
`IOC_SCALE_DB=ioc-scale-db` and `IOC_SCALE_DB_PORT=5432`: the Compose passes them as the
`oxp-api` host and port. It also needs `CACHE_ENABLED=false`: with the API response cache on,
the live topology can return a stale tool input for a later call of the same session. CFN is neither built nor overridden: the image and platform come from the CF deployment's
Compose, whose current pin carries `span_id` in `GetDisposition`. Both GHCR packages require read access.
`DEMO_ENV_FILE` selects local demo configuration, and shell `DEMO_PLATFORM` takes precedence
over that file for image builds.
`DEMO_COMPOSE_OVERRIDE` optionally appends a local Compose override, for example to
avoid fixed CF container-name conflicts during isolated qualification. It does not
automatically isolate published ports or external services.

## Sender Qualification - 2026-10-08

This section records historical profiles, including the SRE demo retired on
2026-10-13, the Financial Assistant demo removed on 2026-10-14 and the previous NOA ingress path.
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
