# NOA A2A MAS

Build the business code from the sibling `oxp-sample-apps/noa-trip-planner-a2a`
checkout. Local transport adapters retain the moderator, schedule, itinerary and
concierge agents, MCP tools and the demo UI. Do not copy the MAS into this demo.

## Coverage

| Profile | Governed calls | Other calls |
|---|---|---|
| `envoy` (default) | Ingress, three specialist A2A delegations, specialist MCP and all four agent LLM clients | OXP/OTLP publication and health checks |
| `shadi` | Ingress and three specialist A2A delegations through trusted sender hosts | Direct, instrumented LLM/MCP |
| `none` | None; upstream SLIM baseline | Native Observe instrumentation |

Envoy uses 17 exact protected routes with certificate-bound source identities.
The trusted transport publishes the held request to OXP before dispatch. CFN asks
the deterministic Fake CE for a disposition; the shared Go filter applies it.
A blocked request does not invoke its upstream. SHADi writes authorization and
linked reply observations; Envoy writes final mediation records.

## Run

Configure the sibling CF deployment `.env` and copy this demo's `.env.example`
to `.env`. Set `AI_GATEWAY_BASE_URL`, `AI_GATEWAY_API_KEY` and `NOA_LLM_MODEL`.
`NOA_SAMPLE_SOURCE` selects the upstream directory and defaults to the sibling sample.

Builds require private CF module access. For source-built OXP, configure
Artifactory credentials in the CF deployment's ignored `.env.build`, using
[the build-only template](../../shared/.env.build.example).
`DEMO_BUILD_ENV_FILE` selects another build credential file. Keep build credentials
out of runtime `.env` files. Stop competing demos because CF names and ports are shared.

```sh
make demo name=noa adapter=envoy infra=docker
make demo name=noa adapter=envoy infra=docker action=verify
make demo name=noa adapter=envoy infra=docker action=test
make demo name=noa adapter=envoy infra=docker action=down
# Reuse prepared images and retained database volumes.
make demo name=noa adapter=shadi infra=docker build=false
```

UI: http://localhost:18090. Explorer: http://localhost:18091. API:
http://localhost:18095. Use the general `scripts/demos/demo.sh` launcher.
Explicit container names have no numeric Compose suffix. Local images use Docker's
native platform; CF prebuilt images retain their configured platform.

## Declarative Envoy configuration

Edit [envoy.yaml](envoy/envoy.yaml) for listeners, forwarding routes, clusters,
mTLS and the Wasm -> Go enforcement -> router filter chain.
[sidecar-spec.yaml](envoy/sidecar-spec.yaml) binds protected paths to MAS, source,
destination, protocol and certificate URI SAN using the
[standard schema](../../../deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample).

The shared [preparer](../../shared/envoy/config/prepare.py) provisions development
certificates, binds the selected MAS ID and substitutes gateway host/port/path/TLS.
It does not construct topology. Prepared files and keys stay in ignored
`.local/envoy-credentials`. GET `/readiness` is the sole forwarding bypass;
unknown paths have no catch-all route.

The centralized Envoy receives agent requests on its authenticated listener, so
the filter selects `mediation.inbound`, including agent-to-LLM and agent-to-MCP
calls. Use `outbound` for an egress listener beside an agent; it is not an extra
coverage requirement for this centralized topology.

## Native telemetry

The MAS exports native AGNTCY Observe spans/events through
`OTLP_HTTP_ENDPOINT=http://otel-collector:4318`. The normal Envoy run contains
`a2a.message.sent/received`, `llm.started/completed`, `mcp.message.sent` and
tool/topology events in OXP ClickHouse. The six custom Start/End aliases are removed.
CASA owns any mapping to its lifecycle vocabulary.

The demo transport publishes held-request proposals through the existing Observe
tracer/export pipeline, without a parallel provider. These are Fake CE evidence,
not duplicate Agent/LLM/MCP lifecycle events. The proposal ends and the SDK flushes
before bounded OXP visibility checks and dispatch; a collector ACK alone is insufficient.
Enforcement adapters continue to use the backend core for pre-dispatch
decisions. Native telemetry alone does not prove allowance or execution; compare
audit records, exact proposals and execution evidence. Use synthetic demo data:
proposals intentionally contain request content.

## Qualification and limits

`action=verify` exercises UI -> moderator -> all three specialists -> MCP/LLM,
then blocks all 17 Envoy routes and correlates audit/OXP/ClickHouse evidence.
It injects CFN/OXP/adapter outages, checks unchanged independent agent/MCP/LLM counters and
restores dependencies. Evidence lives under ignored `integration-results/noa/`.
MCP and the LLM gateway have demo-only request counters at their destination;
the LLM forwarding witness makes no policy decisions or duplicate lifecycle events.
See [current qualification](../../../docs/specs/noa-envoy-full-coverage.md).

The current Envoy profile has live qualification. Full SHADi negative qualification
and its missing native MCP log-event check remain open. Earlier narrower runs do
not qualify the rebuilt profile.

This is a trusted/cooperative white-box demo, not a production sandbox. Network
separation blocks tested direct agent/MCP paths; universal containment,
replay-resistant publication and arbitrary HTTPS interception remain outside scope.
The Fake CE uses deterministic fixture policies, not CASA or a production semantic CE.
`down` preserves shared database volumes.

## Layout

- `compose/`: upstream baseline and enforced adapter overlays.
- `config/`: demo-owned bootstrap and Fake CE policies.
- `envoy/`: declarative Envoy and sidecar YAML.
- `runtime/`: transport integration around upstream business code.
- `verification/`: normal-flow, denial, correlation and outage drivers.
- `ui/`: retained demo UI.
