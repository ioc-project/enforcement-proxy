# NOA A2A MAS

One demo uses the existing `oxp-sample-apps/noa-trip-planner-a2a` MAS.
SHADi governs moderator -> schedule_agent delegation. The Envoy overlay now
routes all three specialist delegations, agent-scoped MCP and four agent LLM
clients through authenticated enforcement routes. Full allow/block/outage
qualification of the expanded Envoy coverage is still pending.
Its proposal publisher creates and exposes the exact held A2A activity in OXP.
A private socket sends that item to the trusted noa-moderator host, which uses
upstream SHADi AgentVerifier and sends directly to noa-schedule-agent over SLIM.
The receiver verifies identity/destination and invokes the existing Python
schedule executor through another private socket. In the Envoy flavour, Go socket
bridges carry that same held message through a configured HTTP/mTLS route and the
Go/Wasm filter. This private framing is not a claim of full A2A HTTP-binding conformance.

MCP and LLM are functional but **ungoverned in SHADi**. Both adapters use the same MCP-backed
specialists, application API and UI. Their enforcement evidence has different semantics:
SHADi emits authorization plus linked reply observations; Envoy emits final mediation records.

In SHADi, other itinerary/concierge routes retain their ordinary SLIM routing node and
remain ungoverned. That node is not an enforcement relay. The governed schedule
handler is not registered on it, and schedule sends have no direct fallback.

## Run

The launcher boots the shared CF/OXP/controller/Explorer stack directly; another
demo does not need to be running. Configure the sibling CF deployment `.env` and
copy this demo's `.env.example` to `.env`. Provide `AI_GATEWAY_BASE_URL`,
`AI_GATEWAY_API_KEY` and `NOA_LLM_MODEL` in the combined environment. Local builds
require GitHub credentials for the private CF Go module. Stop competing demos
first because CF service names and ports are shared.

Follow the CF deployment source-build setup: the sibling `oxp-lib` checkout must
use `feat-complete-docker-pipeline`. Configure `ARTIFACTORY_USERNAME` and
`ARTIFACTORY_PASSWORD` once in `ioc-scale-cf-deployment/.env.build` (ignored by Git),
using [the build-only template](../../shared/.env.build.example).
`DEMO_BUILD_ENV_FILE` can select a different local file; exported values take precedence.
Do not put these build credentials in the CF runtime `.env`, which is passed to services.
The launcher builds `oxp-api:local` through the CF Compose and its BuildKit secrets.

```sh
export NOA_SAMPLE_SOURCE=/absolute/path/oxp-sample-apps/noa-trip-planner-a2a
export GITHUB_TOKEN="$(gh auth token)"
export DEMO_OXP_API_IMAGE=oxp-api:local
make demo name=noa adapter=shadi
make demo name=noa adapter=shadi action=test
make demo name=noa adapter=shadi action=verify
make demo name=noa adapter=shadi action=fail-closed
# Switch without deleting shared data; use build=false only with prepared images.
make demo name=noa adapter=envoy
make demo name=noa adapter=envoy action=verify
make demo name=noa adapter=envoy action=fail-closed
make demo name=noa adapter=envoy action=down
```

UI: http://localhost:18090. Explorer: http://localhost:18091. NOA API:
http://localhost:18095. Controller defaults to `controller:8081`
on the shared network; override `DEMO_CONTROLLER_ADDRESS` for an existing stack.
OXP/OTLP internal addresses are configurable with `DEMO_OXP_URL` / `DEMO_OTLP_URL`.
Generated local credentials stay in ignored `.local/credentials` or
`.local/envoy-credentials`. `down` retains database volumes.

## Explicit Limits

No external receiver CF gate. Replies are sender observations. No universal
containment: NOA is the existing white-box process, not a newly sandboxed MAS.
In SHADi, LLM, MCP and other delegation routes remain outside coverage. Envoy's
expanded coverage is not yet fully qualified; the existing verification drivers
still assert the narrower schedule-only profile. The real CF/OXP qualification
checks activity identity, deterministic CE rules and independent schedule
execution counters; OXP failure must prevent submission and CF failure must
prevent execution.

## Qualification

### Explicit call events

The NOA overlay emits `AgentCallStart`, `AgentCallEnd`, `LLMCallStart`,
`LLMCallEnd`, `MCPCallStart` and `MCPCallEnd` as OpenTelemetry span events.
`OXP_OTLP_URL` sends them through the Collector to ClickHouse, independently of
Observe auto-instrumentation. Call spans are separate from `.proposed` activities
used for enforcement; payload bytes and activity references remain unchanged.
Start means a call attempt, not proof of upstream execution. End records transport
completion, block, error or cancellation; HTTP streams finish after body consumption
or close, not at response headers. MCP initialize/discovery POSTs are also observed.
These events do not turn SHADi's ungoverned MCP/LLM paths into enforced paths.
Events carry source/destination, trace/span correlation and safe outcome/error types,
not provider credentials, prompts or exception messages. Proposed activity content
is still intentionally captured separately: use synthetic demo data only.

```sh
docker exec ioc-scale-oxp-clickhouse clickhouse-client --query '
SELECT arrayJoin(`Events.Name`) AS event, count()
FROM default.otel_traces
WHERE Timestamp > now() - INTERVAL 1 HOUR
GROUP BY event ORDER BY event'
```

`verify` tests controlled tool selection and real LLM-driven moderator delegation,
correlates exact OXP/ClickHouse activity with the audit decision, and checks independent
schedule execution counters. `fail-closed` injects isolated OXP and CF failures and
restores normal configuration. Evidence is saved under `integration-results/noa/`.
See [shared evidence and limits](../../shared/README.md).
On 2026-10-09 both adapters passed live qualification first with the published
OXP image and then with `oxp-api:local`, built from `oxp-lib` commit `fcc94be`.
Both source-image runs passed controlled and real-moderator allow/block plus
isolated OXP/CF fail-closed checks. Shared database volumes were reused.

## Layout

- `compose/`: application, adapter overlays and fault-injection overrides.
- `app/`: Dockerfile and source overlay applied to the upstream sample.
- `verification/`: live delegation and fail-closed checks.
- `ui/`: the reused NOA UI.

Environment and local credentials remain at the demo root in ignored files.
The authorization service has its own shared-network name; `demo-verifier` is
only a private alias for this profile's trusted hosts.
