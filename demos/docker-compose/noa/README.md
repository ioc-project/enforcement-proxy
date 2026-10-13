# NOA A2A MAS

This demo builds one MAS from the sibling `oxp-sample-apps/noa-trip-planner-a2a`
checkout: a moderator, schedule, itinerary and concierge agents, plus a separate
MCP tool server. The samples `oxp-sample-apps/noa` and `noa-trip-planner` are
independent applications and are not build inputs.

The MAS uses its native `/app/bin/main` and `/app/bin/mcp-server` entrypoints.
The upstream A2A HTTP and optional mTLS clients are available in
[oxp-sample-apps PR #40](https://github.com/cisco-eti/oxp-sample-apps/pull/40),
branch `feat/noa-a2a-http`, tested at commit `90e3982`. Build from a checkout
that includes those changes. SLIMRPC remains the upstream default.

## Coverage

| Profile | Governed calls | Other calls |
|---|---|---|
| `envoy` (NOA default) | Moderator-to-specialist A2A, specialist MCP and all four agent LLM clients | UI-to-MAS, native Observe export and health checks |
| `shadi` | Existing ingress/A2A demo adapter through trusted sender hosts | LLM/MCP; full qualification of the rebuilt profile is pending |
| `none` | None; upstream SLIM baseline | Native Observe instrumentation |

The UI belongs to the demo. It calls the MAS API over `http://noa:8000` and
has no instrumentation, client certificates or Envoy configuration.

Envoy mediates calls emitted by the MAS through one internal mTLS listener,
`8444`, using `mediation.outbound`. Its 16 exact routes cover six A2A
send/stream paths, six MCP call/control paths and four LLM paths. The demo
publishes no Envoy ingress port and configures no inbound route.

The Go filter asks real CF for a disposition and applies ALLOW, BLOCK or the
configured failure posture before forwarding. The current Fake CE uses
deterministic trace references: `POST /demo/decisions/block` arms a reference;
unarmed references allow. The NOA Compose disables the Fake CE OXP resolver and
policy mount. Evaluation by content remains pending.

## Run

Configure the sibling CF deployment `.env`, copy this demo's `.env.example`
to `.env`, and set `AI_GATEWAY_BASE_URL`, `AI_GATEWAY_API_KEY` and
`NOA_LLM_MODEL`. `NOA_SAMPLE_SOURCE` selects the upstream checkout and defaults
to the sibling `noa-trip-planner-a2a` directory.

Builds require `GITHUB_TOKEN` with access to the private CF Go module.
Source-built OXP also needs Artifactory credentials in the CF deployment's
ignored `.env.build`; use [the build-only template](../../shared/.env.build.example).
`DEMO_BUILD_ENV_FILE` selects another build credential file. Runtime environment
files must not contain Artifactory credentials. Stop competing demos before
startup because CF names and ports are shared.

```sh
make demo name=noa adapter=envoy infra=docker
make demo name=noa adapter=envoy infra=docker action=verify
make demo name=noa adapter=envoy infra=docker action=test
make demo name=noa adapter=envoy infra=docker action=down
# Reuse prepared images and retained database volumes.
make demo name=noa adapter=envoy infra=docker build=false
```

UI: http://localhost:18090. Explorer: http://localhost:18091.
The Envoy-profile MAS API is internal; the former port `18095` is not published.
`down` stops the NOA workload/adapter path and preserves shared services and volumes.

The shared audit service is `mediation-core`, image `ioc-scaling-enforcement-mediation:dev`,
with journal address `mediation-core:8081`. The launcher builds that image from
`deployments/docker/Dockerfile.ioc-mediation-core`.

## Declarative Envoy configuration

[envoy.yaml](envoy/envoy.yaml) defines the listener, exact rewrites, clusters,
mTLS and Wasm -> Go enforcement -> router order.
[sidecar-spec.yaml](envoy/sidecar-spec.yaml) binds each path to MAS, source,
destination, protocol and certificate URI SAN under the
[standard schema](../../../deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample).

The shared [preparer](../../shared/envoy/config/prepare.py) provisions development
certificates, binds the MAS ID and substitutes gateway host/port/path/TLS.
Generated files and keys stay in ignored `.local/envoy-credentials`.
The UI reaches the moderator directly; agent clients use Envoy.
Unknown paths have no catch-all forwarding route. The LLM cluster verifies
gateway HTTPS. This is a centralized proxy, not one Envoy sidecar per agent.

## Native telemetry

The MAS exports AGNTCY Observe telemetry through
`OTLP_HTTP_ENDPOINT=http://otel-collector:4318`. Native A2A, LLM, MCP and
tool/topology events reach OXP ClickHouse. Envoy and the UI do not publish
evidence to OXP. The Envoy profile loads no demo Python transport wrapper or
pre-call proposal publisher. CASA owns mapping to its lifecycle vocabulary.

## Qualification and limits

The NOA integration PoC uses the supplied
PDF as its guide, with Fake CE as the sole CE for this demo. CASA and Security
Detection are excluded. Native callbacks, exact payload/CF/OXP references and
local Cognition Store write/read have been demonstrated. **Content-based BLOCK
is required and remains unqualified**, so the PoC is not yet accepted.

A2A routes set `activity_context: a2a_observe`; the Go filter extracts
`message.metadata.observe.traceparent` from the complete JSON body. Missing or
invalid metadata fails closed without header fallback. Wasm remains before Go;
request/header bytes stay unchanged. MCP tool calls use `params._meta.traceparent`;
control messages may use an existing HTTP carrier. NOA Wasm uses preserve mode,
and explicit route modes never manufacture a trace context. `verification/poc.py` records native
callback and reference evidence against the isolated PoC services, including
an explicit false content-BLOCK result when the binding is unavailable.

`action=verify` first runs UI -> moderator -> three specialists -> MCP/LLM
against the real destinations. It then exercises the deployed Envoy image,
Go/Wasm filters, certificates and route tables with an isolated test-only recorder.
ALLOW executes once with unchanged bytes; BLOCK and CF outage execute zero times.
The driver correlates exact final audits, checks zero journal loss/failure/pending
delivery, restores CF and removes its test containers/network.

The earlier source-topology qualification on 2026-10-12 passed with 230 native
Observe spans and 48 controlled cases across 16 MAS routes. See
the recorded qualification history in Beads tzm9.
Those runs preceded the shared service/image rename in commit `427e799`.
The renamed executable/image was subsequently rebuilt and qualified through
`make demo name=noa adapter=envoy infra=docker action=verify build=false`
on 2026-10-13, with a fresh local stack.

The corrected PoC stack now runs upstream main `ecfa422` with Observe `1.0.51`.
It passed the native flow, 60 controlled cases and five invalid-context audit
cases. Two concurrent native calls remained held for twenty seconds without
reaching the destination, but their linking parent/content evidence was absent
before release. The latest fresh-stack run passed the native flow and 60
controlled cases. Content BLOCK and same-trace content isolation remain
unqualified; Beads tzm9 and z2uh retain the acceptance blockers.

The current result proves deterministic transport/disposition enforcement.
Content evaluation, CASA qualification, universal containment, opaque HTTPS
interception and full rebuilt SHADi qualification remain outside that result.
Audit delivery is best effort. Use synthetic data because native telemetry and
audit capture can retain request content.

## Layout

- `compose/`: upstream baseline and adapter configurations.
- `config/`: NOA bootstrap and deferred Fake CE policy JSON.
- `envoy/`: declarative Envoy and sidecar YAML.
- `runtime/`: SHADi transport integration and tests.
- `verification/`: native-flow and controlled enforcement drivers.
- `ui/`: demo interface.
