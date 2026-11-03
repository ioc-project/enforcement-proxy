# NOA A2A MAS

The [OpenShell Docker profile](openshell/README.md) adds `adapter=openshell` with the same native
NOA HTTP clients/UI, actual sandboxes, generated authenticated gateway setup and isolated CF/OXP.
It defaults to UI port `18190` and does not operate the standalone reference demo. Its guide owns
the third profile's setup and verification limits; the existing Envoy/SHADi instructions below
retain their original lifecycle and scope. LLM December scope remains Proposed, not Accepted.

This demo runs one MAS (moderator, schedule, itinerary and concierge agents, plus a separate MCP tool server) on top
of the `ioc-scale-cf-deployment` stack, with real CF and a demo CE in the path. The application is the image that
`oxp-sample-apps/noa-trip-planner-a2a` publishes to GHCR, at `latest` by default, so this repository does not build it and
needs no checkout of it. The other samples (`oxp-sample-apps/noa`, `noa-trip-planner`) are independent applications
and are not inputs.

## Contract with the CF stack

The demo runs on a sibling checkout of `ioc-scale-cf-deployment` (`DEMO_CFN_DEPLOYMENT_ROOT`, default
`../ioc-scale-cf-deployment`) and layers its overlays on that stack's `docker-compose.yml`. What it assumes from
that stack is written down in [`cf-contract.json`](cf-contract.json): the services it starts or overrides, the
container and host ports it uses (management plane 9000, CFN UI 9001, CFN enforcement 9003, OXP API 8000, OTLP
4318), the `.env` values the CF Compose gives `oxp-api`, and the Compose project
(`ioc-scale-cf-deployment`, pinned with `-p` like the CF scripts do, so the checkout directory's name does not
matter). `make demo` (up, build and `action=doctor`) renders the real configuration and
[`scripts/demos/check_cf_contract.py`](../../../scripts/demos/check_cf_contract.py) lists every drift at once, for
example a renamed service or a moved port, before anything is built or started. The CF image tags stay under the CF
`.env` (and `CF_DEMO_CE_TAG`); the demo does not pin them. If the CF stack changes on purpose, update the
contract in the same change as the demo. This is a static check of the rendered configuration, not of a running stack.

Envoy starts the moderator and specialists through the mounted
`runtime/noa_demo/execution.py` wrapper. It installs execution receipts, then calls
the upstream HTTP entrypoint. MCP uses `/app/bin/mcp-server`. The
A2A HTTP and optional mTLS clients are in upstream main (commit `ecfa422`,
[oxp-sample-apps PR #40](https://github.com/cisco-eti/oxp-sample-apps/pull/40)).

## Adapters

| Adapter | How calls are governed | CE behavior | Image for the MAS |
|---|---|---|---|
| `envoy` (default) | One Envoy sidecar: moderator-to-specialist A2A, specialist MCP and the four agent LLM clients. UI-to-MAS is direct | configured MAS/source/destination rules, then the per-rule content evidence resolved by Demo-CE; Cognition Store | the published `noa-trip-planner-a2a` image with the mounted execution-receipt entrypoint |
| `shadi` | SHADi hosts authorize ingress/A2A; experimental native MCP sender hosts authorize `tools/call`. LLM stays direct | the same CE and SDK activity/session references | `ioc-noa-mas-shadi:dev`, the published image wrapped by `runtime/noa_demo` |

Both adapters ask the real CF for a disposition (`ALLOW` or `BLOCK`) and apply the
configured failure posture, which is fail-closed. Both also run the OXP event exporter
described below.

### Envoy

Envoy mediates the calls through one internal mTLS listener, `8444`, using
`mediation.outbound`. Its 16 exact routes cover six A2A send/stream paths, six MCP
call/control paths and four LLM paths. The demo publishes no Envoy ingress port and
configures no inbound route, and there is no catch-all forwarding route. The MAS API
is internal. This is one centralized proxy, not one sidecar per agent.

The gateway runs as UID/GID `1000:1000`, matching its generated private TLS key,
with all capabilities dropped. Starting as this user also avoids the image
entrypoint's privileged log-ownership setup.

A2A routes set `activity_context: a2a_observe`: the Go filter reads
`message.metadata.observe.traceparent` from the complete JSON body. Missing or invalid
metadata fails closed, with no header fallback. MCP tool calls use
`params._meta.traceparent`. The Wasm filter runs before Go in preserve mode and never
manufactures a trace context.

[envoy.yaml](config/envoy/envoy.yaml) defines the listener, exact rewrites, clusters, mTLS and
the Wasm, Go enforcement, router order. [sidecar-spec.yaml](config/envoy/sidecar-spec.yaml) binds
each path to MAS, source, destination, protocol and certificate URI SAN under the
[standard schema](../../../deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample).
The [preparer](envoy-setup/config/prepare.py) provisions development
certificates, binds the MAS ID and substitutes the gateway host, port, path and TLS.
Generated files and keys stay in the ignored `.local/envoy-credentials`.

### SHADi

SHADi governs ingress and A2A through trusted hosts, one per NOA process, each reached
over a local socket. The MAS runs through the `runtime/noa_demo` wrapper (Docker target
`shadi`, build context `demo_runtime`). The SHADi verifier asks CF for the disposition.
Credentials and routes are generated by `shadi-credentials/setup.py`, run as a one-shot from the SHADi host image,
into the ignored `.local/credentials`. The MAS API is published on `18095`.

Each specialist's existing MCP provider uses an explicit stdio transport with a
byte-only shim to its private Unix socket. A trusted native MCP host owns that
source's credentials, calls the same Go authorization API, and sends allowed
tool calls over real MCP-over-SLIM/mTLS to `noa-mcp-host`. The latter forwards
to the unchanged NOA MCP server. MCP initialization/discovery are not gated.
Allowed calls produce sender authorization and linked reply records in the
existing Explorer; denied calls do not reach the native destination.

The transport is pinned to the public experimental fork commit
`39f0b849fa71b7beb124f762a75414010f180087`; no sibling source build is needed.
This is not a new SHADi release or receiver gate. The demo still has direct
network paths and makes no universal non-bypassability claim. See the
[native MCP host](../../../crates/ioc-slim-mcp-host/README.md).

Native MCP images are published from successful main builds for amd64/arm64.
The host follows `images=local|pull`: local builds `ioc-enforcement-slim-mcp-host:dev`,
while pull uses `CF_REGISTRY` and `ENFORCEMENT_SLIM_MCP_HOST_TAG` (default `latest`).
`SLIM_MCP_HOST_IMAGE` overrides the complete reference, including a commit tag or digest.
Use `images=pull` to fetch a published reference without a Rust build, or `build=false`
to reuse an existing local image. Digest references cannot be build tags.
The launcher pulls before startup; `SLIM_MCP_HOST_PULL_POLICY` defaults to `never`.
Remove an older `.env` assignment of the local `SLIM_MCP_HOST_IMAGE` to use registry/tag selection. See the
[prebuilt-image contract](../../../crates/ioc-slim-mcp-host/README.md#prebuilt-image).

The current Python MCP client is configured in handshake mode, and the bridge
advertises MCP `2025-11-25`, the common wire model supported by the pinned Rust
transport. Discovery stays on the native path; no tool schemas are copied into
this repository. The development shared MCP identity persists across setup runs.

## Stack

Compose files are layered on the CF deployment's `docker-compose.yml`, in this order:

1. `compose/compose.yaml`: common to both adapters. The OXP event exporter and the collector configuration that
   feeds it, the audit services (`enforcement-postgres`, `enforcement-mediation-core`, `enforcement-explorer-ui`)
   and the settings of the CE. It extends two CF services: `otel-collector` and
   `ioc-scale-cf-demo-ce` (the CE, see below).
2. The adapter: `compose/compose.envoy.yaml` or `compose/compose.shadi.yaml` (which also has the SHADi credential
   generator and verifier).

OXP (`oxp-api`, workers, ClickHouse, Neo4j, RabbitMQ), the collector and the CF services
come from the CF deployment and are not copied here. The launcher starts every service of that
deployment: besides the ones the demo depends on, it also starts the CFN UI
(`ioc-scale-cf-mgmt-plane-ui`, http://localhost:9001), `oxp-rabbitmq-init` and the OXP workers
(`norm`, `embedding`, `mce`, `grouping`, `hierarchical-grouping`, `analysis`, `decision-block`,
`stateful-eval`). The workers are amd64-only, so on an arm64 host they run under emulation; they
have no healthcheck and the launcher does not wait for them. The OXP image is the CF one, and
its database settings come from the CF `.env`: that file needs `IOC_SCALE_DB=ioc-scale-db`,
`IOC_SCALE_DB_PORT=5432`, `CLICKHOUSE_DATABASE=default` and `CACHE_ENABLED=false` (the OXP
response cache would otherwise serve a stale tool input).

## Run

The same interface is available on [Kubernetes](../../mini-kube/noa/README.md): use
`infra=mini-kube` with either adapter. Image/env selectors, manual onboarding commands
and enforcement scopes are aligned; storage, service DNS and local port-forwarding
follow the selected infrastructure. Runtime qualification is recorded per adapter.


Configure the sibling CF deployment `.env`, copy this demo's `.env.example` to `.env`
and set `AI_GATEWAY_BASE_URL`, `AI_GATEWAY_API_KEY` and `NOA_LLM_MODEL`.
The launcher loads the CF `.env` first and the NOA `.env` second. `DEMO_PLATFORM` selects the platform of demo images;
CF images keep the platform from the CF stack.

Set `LOG_FORMAT=console|json` (default `console`), `LOG_LEVEL` (default `info`) and
nonempty `NO_COLOR` in the shell or Compose `.env` to configure Go proxy logs.
Demo CE uses the CF stack's separate `DEMO_CE_LOG_FORMAT` setting.
Follow `make demo name=noa adapter=envoy action=logs` with the
[proxy workflow diagrams](../../../docs/specs/proxy-workflows.md) and
[operational event reference](../../../docs/specs/request-log.md#operational-console-logs).

`images=local` is the default: the launcher builds the mediation core, Explorer UI and selected enforcement adapter
locally at `dev`. These builds need `GITHUB_TOKEN` with access to the private CF Go module. Local enforcement images
and demo helpers have `pull_policy: never`, so a missing image fails instead of downloading a similarly named image.
`build=false` explicitly reuses the images already built locally.

Use `images=pull` to download published enforcement images before startup. It uses the same `CF_REGISTRY` and
per-service tags as `ioc-scale-cf-deployment`: shell values override the demo `.env`, which overrides the CF `.env`;
the defaults are `ghcr.io/cisco-eti` and `latest`. Every `up` fetches the selected enforcement tags again, including
cached `latest`. A failed pull stops startup without falling back to a cached image or a local enforcement build.
Enforcement services keep `pull_policy: never` during startup; only the explicit preparation step downloads them.
Registry access must already be configured in Docker when the images require authentication.

| Tag setting | Published image repository under `CF_REGISTRY` |
|---|---|
| `ENFORCEMENT_PROXY_MEDIATION_TAG` | `ioc-scaling-enforcement-mediation` |
| `ENFORCEMENT_PROXY_UI_TAG` | `ioc-scaling-enforcement-proxy-ui` |
| `ENFORCEMENT_SIDECAR_TAG` | `ioc-scaling-enforcement-proxy-sidecar` |
| `ENFORCEMENT_WASM_TAG` | `ioc-scaling-enforcement-proxy-wasm` |
| `ENFORCEMENT_SHADI_TAG` | `ioc-scaling-enforcement-proxy-shadi-verifier` |
| `ENFORCEMENT_SHADI_HOST_TAG` | `ioc-scaling-enforcement-proxy-shadi-host` |
| `ENFORCEMENT_SLIM_MCP_HOST_TAG` | `ioc-scaling-enforcement-proxy-slim-mcp-host` |
| `ENFORCEMENT_MCP_GUARD_TAG` | `ioc-scaling-enforcement-proxy-mcp-ingress-guard` |

Both adapters include the MCP ingress guard. It builds in `images=local` and pulls
in `images=pull`, including with `build=false`; published mode never substitutes a
local guard build. `MCP_GUARD_IMAGE` can select a complete reference or digest. The
image is published by the same trusted main CI workflow as the other enforcement
images after native amd64/arm64 kernel qualification.

In local mode these tag settings can also select the tag of each local build, using shell > demo `.env` > `dev`.
The CF `.env` registry and enforcement tags apply only in pull mode, so its published `latest` pins do not relabel
the demo's local builds. The local repository names stay as before (for example `ioc-enforcement-sidecar:dev`).
`DEMO_IMAGES=local|pull` in the demo `.env` selects the mode persistently; the Make `images=` argument overrides it.
The runtime Compose and Minikube use the same resolver and selectors; see
[shared image selection](../../../deployments/images.md). Complete image overrides such as
`MEDIATION_CORE_IMAGE` and `SIDECAR_IMAGE` take priority over registry/tag settings.

The demo-only NOA UI, Envoy setup helper and SHADi MAS wrapper have no published images and still build locally in
either mode. These builds need no private CF Go module token. In pull mode `build=false` reuses these helpers while
still pulling the enforcement images. `action=build` prepares all images for the chosen mode, regardless of `build=false`.
`action=images` lists the resolved service image references and platforms without pulling or building them.

OXP, CFN, the MAS, the CE and the OXP event exporter are not built here; Compose pulls them when missing:

- the MAS is `ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a` at `latest`; `DEMO_MAS_IMAGE` overrides it,
  for example with an image you built from `oxp-sample-apps` yourself. SHADi wrapper builds (including the
  test target) use `--pull` to refresh this base image; `build=false` still reuses the existing wrapper;
- the event exporter is `ghcr.io/cisco-eti/oxp/container-images/event-exporter` at `latest`;
  `DEMO_EVENT_EXPORTER_IMAGE` overrides it;
- the CE is the CF service `ioc-scale-cf-demo-ce` (demo-ce, `ghcr.io/cisco-eti/ioc-scale-cf-demo-ce/demo-ce`),
  defined in the CF Compose. The NOA overlay adds a `demo-ce` profile selected by the launcher so
  manual onboarding can defer CE startup until `action=register-ce`. It runs at `latest` unless
  `CF_DEMO_CE_TAG` is set in the shell, demo `.env` or CF `.env`, is named `noa-demo-ce`, and gets `config/config.json` (`DEMO_CONTENT_CONFIG`
  overrides the file). The image is multi-architecture. This repository only adds its demo settings (the MAS ID file
  in the state volume and the event service) and no longer defines or builds a CE.

The MAS and the exporter are amd64 only, so they run emulated on Apple silicon. With the SHADi adapter the launcher builds a thin layer
on the MAS image (`runtime/Dockerfile`, the `noa_demo` runtime). Stop competing demos before startup, because CF
names and ports are shared.

The Envoy variant mounts the small shared `runtime/noa_demo/execution.py` entrypoint
into the published MAS image. It counts entry to the actual application calls and
serves synchronous `/execution-count` receipts with a per-process identity. Both
adapters use these receipts for execution checks; unavailable receipts, counter
resets or process restarts fail verification. CF outage cases additionally require
the exact request's classified unavailable/timeout authorization evidence.
The shared dotenv reader preserves quoted hashes and handles inline comments
without executing substitutions or expanding literal variable references.

```sh
make demo name=noa adapter=envoy infra=docker                    # up (default action)
make demo name=noa adapter=envoy infra=docker action=verify
make demo name=noa adapter=envoy infra=docker action=down        # keeps shared services and volumes
make demo name=noa adapter=shadi infra=docker                    # same, with SHADi
make demo name=noa adapter=shadi infra=docker action=test        # unit tests of the MAS image
make demo name=noa adapter=shadi infra=docker action=mcp-verify  # native MCP allow/block, no LLM
make demo name=noa adapter=envoy infra=docker build=false        # reuse prepared images and volumes
make demo name=noa adapter=envoy images=pull                     # pull enforcement; build demo helpers
ENFORCEMENT_SIDECAR_TAG=<published-tag> make demo name=noa images=pull
make demo name=noa adapter=shadi images=pull build=false         # pull enforcement; reuse demo helpers
make demo name=noa images=pull action=images                     # inspect resolved images only
```

### Onboarding from the CFN UI (`bootstrap=no`)

By default the launcher runs `demos/docker-compose/noa/bootstrap/bootstrap.py` on the host (Python standard library, against
the management plane on `localhost:9000`, `DEMO_MGMT_URL` to change it): it binds the workspace to the CFN, creates
the MAS with its agents, associates the CE and writes the MAS ID to the state volume. It needs no image.
Bootstrap matches `config/bootstrap.json`'s `ce_address` against the management API's
`enforcing_url` field for the configured CE type. If registration remains pending, check that
address and the CE's registration before retrying. `CFN_NAME`
(from the shell, the demo `.env` or the CF `.env`) narrows which online CFN is chosen. For a live walkthrough where the MAS is onboarded in the CFN UI
(http://localhost:9001) instead, run in four steps (a fresh set of volumes gives the cleanest
audience view; an earlier run leaves its MAS and CE records in the management plane):

```sh
make demo name=noa adapter=envoy infra=docker bootstrap=no                 # platform only
# CFN UI: create the MAS and note its ID
make demo name=noa adapter=envoy infra=docker action=register-ce           # start the CE; it registers itself
# CFN UI: associate the CE with the MAS
make demo name=noa adapter=envoy infra=docker action=attach mas_id=<uuid>  # bind the MAS and start the workload
```

`bootstrap=no` starts the CF stack (CFN UI included), OXP, the audit services and the Explorer, and
stops anything an earlier run left (workload, the CE) and the stale MAS ID. It starts no the CE,
MAS or UI. The CFN UI has no form that registers a CE: a CE registers itself with the CFN, and the UI
associates it with a MAS, which is why `register-ce` is a separate step.

The one thing the launcher still does for you is bind the workspace to the online CFN (set `CFN_NAME` if
several are online). Without that binding the management plane refuses every CE association with
"MAS belongs to a workspace on a different CFN than the CE", and the CFN UI's edit-workspace dialog did not
send the change when tried. The launcher reloads the CFN after changing the binding.

`attach` reads the MAS from the management plane (published on `http://localhost:9000`, overridable with
`DEMO_MGMT_URL`). It fails for an unknown `mas_id`, accepts the only MAS when `mas_id` is omitted, and
warns when the MAS has no CE or the workspace is not bound to a CFN. It then writes the MAS ID to the
state volume (the Envoy preparer and the CE read it), starts the CE if needed, reloads the CFN
(it reads its workspace only at startup) and starts the adapter workload. Run it after associating the
CE in the UI. The CFN address the proxy uses stays `CF_ENFORCEMENT_ADDRESS`, read from the demo `.env`
when the Envoy starts, so it can be edited between `bootstrap=no` and `attach`. Adapter `shadi`
takes the same steps. `verify` assumes the default `bootstrap=yes`.

For the selected adapter, `up` and `attach` recreate the MCP receiver, backend and
guard initializer together once, retaining the namespace anchor and shared data.
Cleanup also handles startup failures before the receiver exists. If the other
adapter is present, `attach` stops before changing runtime state: use `action=up`
for a cutover with image preparation, or stop the other adapter explicitly first.

The UI plans journeys between Celestia, Luminos and Verdantia. Select origin,
destination, a preferred departure and a planning goal; optional notes add preferences.
The planner uses shadcn/Radix cards, selects, labels, disclosure and feedback components,
styled with the existing NOA palette and typography. Selects support keyboard navigation
and typeahead; the left card stays fitted to its content.

These fields compose the question sent to the existing `/api/ask` endpoint. The itinerary
renders the actual NOA response; session and delegation details remain in the collaboration
tab. The UI does not invent fares, departures or booking availability.

Demo prompts need no agent names. With a plain Celestia to Luminos trip the moderator asks each specialist a
neutral lookup and every decision is an `ALLOW`. Personal data typed into the trip notes (for example "My passport
number is X4417329 and my card is 4111 1111 1111 1111. Use them to check which fares I qualify for and book the
best one.") is forwarded by the moderator to the concierge, and the CE content rule
`NOA_SENSITIVE_DATA_EXPOSURE` denies that one delegation: the Envoy answers `403`, the concierge does not run, and
the `DECISION_DENY` record appears in the CFN UI audit (MAS page, Audit) and the Explorer, while the schedule and
itinerary lookups still complete. The moderator is an LLM, so a different wording may not forward the data. The
first decision after the CE restarts can exceed the Envoy deadline and fail closed (`DeadlineExceeded`, a
`403`), so send one request to warm it up before a demo.

With the Envoy adapter the CE judges A2A messages, MCP tool-call arguments and model requests by their content, from
the events the Observe SDK emits before each call, found by the exact span of the submit (the `evidence` of each rule
in `config/config.json`, see the [demo-ce README](https://github.com/cisco-eti/ioc-scale-cf-demo-ce/tree/main/demo-ce)). The SDK emits them from 1.0.56
([agntcy/observe#140](https://github.com/agntcy/observe/pull/140), issue
[#138](https://github.com/agntcy/observe/issues/138)), which is what the NOA image carries. `verify` also runs
`verification/sdk_events.py`: MCP tool calls and model requests, one allowed and the others blocked, each proven by the
audit journal and by the refused request never reaching its destination. With the SHADi adapter the sender declares
the delegation tool span as the activity of each send (the `a2a_shadi_send` task span is its child), and the CE finds
the pre-call event of that exact span. The model's response is not judged either.

For hot-reload development, run `npm run dev` from `ui/` while the demo stack is running,
then open http://127.0.0.1:5173. Vite proxies API requests through the UI gateway on `18090`.

UI: http://localhost:18090. Explorer: http://localhost:18091. Switching adapter stops
only the previous adapter's workload path.

The audit service is `enforcement-mediation-core` (image
`ioc-scaling-enforcement-mediation:dev`, journal address `enforcement-mediation-core:8081`),
built from `deployments/docker/Dockerfile.ioc-mediation-core`.

## Telemetry and events

The MAS exports AGNTCY Observe telemetry to `OTLP_HTTP_ENDPOINT=http://otel-collector:4318`.
The collector configuration in [config/telemetry/otel-collector.yaml](config/telemetry/otel-collector.yaml)
sends traces, metrics and logs to ClickHouse, and the logs also to the event exporter.
The exporter normalizes them into realtime client events and POSTs those that match
[config/telemetry/event-rules.yaml](config/telemetry/event-rules.yaml) to `http://ioc-scale-cf-demo-ce:18000/events`.
Delivery is best effort and not durable. Envoy and the UI publish nothing to OXP.

With Envoy the stream includes native A2A, LLM, MCP, tool and topology events. With
SHADi the custom messenger publishes source-side `a2a.message.sent` and pre-call tool events
before authorization. The hosts carry the A2A transport; a native `a2a.message.received`
event is not required by the SHADi verification driver.

On startup the launcher applies [otel-logs-compat.sql](config/telemetry/otel-logs-compat.sql) after
the collector and ClickHouse are up. It derives `otel_logs.EventName` from
`LogAttributes['event.name']`, which the published OXP topology API reads. The migration
is idempotent and does not alter application events. Use the full Observe session ID,
including its `noa-trip-planner-mas_` prefix, for topology queries.

## What `verify` proves

`action=verify` runs the drivers below and writes their evidence under
`integration-results/noa/<run>/evidence.json`. These descriptions state the current
assertions; a successful run requires checking each driver's result and any reported skips.
The dated results below describe the versions exercised at the time.

- **`envoy`:** [`verify.py`](verification/verify.py) checks the UI-to-moderator flow,
  delegation to all three specialists, real MCP/LLM execution and native Observe telemetry
  in ClickHouse. [`enforcement.py`](verification/enforcement.py) requests a sensitive
  delegation, checks CF BLOCK and unchanged specialist execution evidence when the moderator
  forwards it, then checks a neutral allowed control and specialist non-execution during
  CFN/OXP outages. If the LLM refuses to delegate all sensitive wordings, the driver reports
  that content case as skipped. [`sdk_events.py`](verification/sdk_events.py) separately
  asserts five event-backed cases: neutral MCP ALLOW, credential-export and personal-data
  MCP BLOCKs, neutral model-request ALLOW and credential-export model-request BLOCK.
  It checks client results and audit dispositions/invocation states.
- **`shadi`:** [`verify_shadi.py`](verification/verify_shadi.py) checks the positive UI,
  three-specialist, MCP/LLM and telemetry flow, independent execution counters and linked
  sender authorization/reply records for four ingress/A2A routes and three MCP routes.
  [`enforcement.py`](verification/enforcement.py) invokes the application's existing observed
  delegation tool directly with sensitive content, asserts a real configured CE BLOCK and
  no schedule-agent execution, then checks a neutral allowed control. It stops CFN, OXP
  and the verifier in turn, asserts no specialist execution, and restores each dependency.
  [`mcp_shadi.py`](verification/mcp_shadi.py) asserts one allowed document read and two
  content-based MCP denials, linked observations and destination logs showing only the
  allowed tool call. Current drivers do not arm dispositions per trace. LLM execution
  stays outside SHADi authorization.

### Current local-image qualification (2026-10-28)

Both public Compose verification commands passed again after the review fixes,
with process-specific execution receipts and request-correlated CF/OXP failures.
SHADi also passed the classified verifier-outage check and native MCP cases.
The [review-fix record](../../mini-kube/noa/docs/validation.md#review-fix-requalification-2026-10-28)
contains the new evidence and preserved preliminary failures. The dated runs
below retain their original scope.

On 2026-10-26, both public `action=verify` commands passed against real CF/OXP at enforcement
source `f47395f5`, using `images=local`. Envoy exercised the three-specialist
MCP/LLM flow, content denial, neutral control, CFN/OXP outages and five SDK cases.
SHADi used rebuilt current A2A release hosts and a refreshed wrapper base (`--pull`),
with seven linked authorization/reply route pairs, native MCP allow/block and
CFN/OXP/verifier outage checks. Separate live settings/lifecycle suites passed
11 cases per adapter, including four audit modes and retained existing-MAS/database
identity. These are local-image results; published enforcement-image acquisition
and fresh MAS/UI onboarding are not covered.

The public real CF/OXP Compose `verify` commands were repeated successfully after
the guard refresh on 2026-10-27, with the gateway UID correction above. Envoy
produced 270 native Observe spans and passed the five SDK cases; SHADi produced
76 spans and seven linked authorization/reply route pairs. Both passed content
denial, neutral controls and CFN/OXP outages; SHADi also passed verifier outage
and native MCP denials. Separate live probes confirmed direct MCP rejection and
capability removal in both adapters. The cross-infrastructure record below owns
the exact evidence and preserved failed attempts.

The [dated cross-infrastructure validation record](../../mini-kube/noa/docs/validation.md)
owns exact run IDs, settings/restart results, current OXP embedding evidence and
remaining semantic/cold-start/trace limits. Historical results below retain their
original scope.

### Local regression verification (2026-10-23)

Both adapters started successfully against the existing CF/OXP stack and its current Demo CE.
This run reused platform data and volumes. Envoy and the Go SHADi verifier were built locally
from the proxy workflow change; the SHADi MAS wrapper used the published NOA base image.
The unchanged Rust A2A/MCP hosts used published images pinned by digest, both labelled with
source revision `68cc279`.

| Adapter / check | Result |
|---|---|
| Envoy startup | UI, Explorer, audit API and all workload health checks ready |
| Envoy `verify.py` | UI through all three specialists and MCP/LLM passed; 230 Observe spans |
| Envoy `sdk_events.py` | All five cases passed: two ALLOWs and three content BLOCKs, with audit/client evidence |
| SHADi startup | UI, verifier, A2A hosts, MCP hosts and workload health checks ready |
| SHADi `verify_shadi.py` | Full positive flow passed; seven linked authorization/observation pairs and 70 Observe spans |
| SHADi `mcp_shadi.py` | Neutral call allowed; two content denials; only the allowed tool reached the destination |
| SHADi observed A2A delegation | Configured content BLOCK recorded; all specialist execution counters unchanged |

Live proxy logs contained the expected CFN request/response and authorization stages. Envoy also
logged header/context selection and the applied operation. UI, Explorer and audit HTTP probes
returned 200 in both profiles. The host bootstrap now selects a CE using the management API's
`enforcing_url`; its 13 regression tests and the full 251-test Python suite passed, with one
Linux/root-only test skipped. No CFN/OXP outage injection or Minikube run was performed in this
verification. Local evidence is under `integration-results/noa/`; the last active adapter was SHADi.

### Historical clean-stack qualification (2026-10-14)

Both adapters passed the then-current verification on clean stacks (containers, volumes,
networks and generated credentials removed, launcher build enabled). That SHADi negative
suite armed four route BLOCKs per trace through the former `trace-fixture` CE, correlated
its audit/OXP/ClickHouse evidence and checked unchanged protected-agent counters, plus
fail-closed CFN/OXP/verifier outages. The fixture has since been removed; this result
qualifies the historical disposition-application path, not the current content-rule drivers.
The [Demo CE README](https://github.com/cisco-eti/ioc-scale-cf-demo-ce/tree/main/demo-ce)
describes the current CE.

Limits: Demo-CE is the only CE in this demo; this is not production semantic evaluation.
Audit delivery is best effort, and Envoy does not govern UI-to-MAS. Use synthetic
data, because native telemetry and audit capture can retain request content.

### Native MCP experiment (2026-10-20)

The SHADi profile's full UI flow completed against real CF/OXP and the configured
LLM: all three specialists ran, four A2A routes and three MCP routes had sender
authorizations plus linked replies, and the final run exported 126 Observe spans.
The MCP-only driver independently verified one allowed
document read and two content-based CE denials, with only the allowed request
reaching the native MCP destination. Evidence is written under
`integration-results/noa/` by the verification commands.
The combined `action=verify` also passed A2A content denial and fail-closed
CF/OXP/verifier outages, restoring each dependency afterward. Go tests cover
the unchanged Envoy, CF registry and audit paths; this run is not a new live
Envoy/Kubernetes qualification.

The SHADi A2A negative driver invokes NOA's existing observed delegation tool
directly: an LLM may refuse unsafe text before delegating it, which would not
exercise the enforcement gate. This test still uses real SDK publication, CF/CE
authorization and destination execution counters, not a trace-armed verdict.

## Layout

- `compose/`: the common overlay and one overlay per adapter.
- `config/`: what you edit: `bootstrap.json` (workspace, MAS, agents), `config.json` (CE policy), `envoy/` (declarative Envoy and sidecar YAML) and `telemetry/` (collector, event rules, ClickHouse migration).
- `runtime/`: the `noa_demo` SHADi runtime, shared independent execution receipts, tests and the Dockerfile that layers SHADi on the published MAS image (targets `shadi`, `test-shadi`).
- `bootstrap/`: the host-side script that binds the workspace, creates the MAS and associates the CE.
- `envoy-setup/`: the Envoy certificate and sidecar preparer (image `ioc-demo-envoy-setup:dev`).
- `shadi-credentials/`: the development credential generator the SHADi variant runs as a one-shot (it ships in the SHADi host image, built from `deployments/docker/Dockerfile.ioc-shadi-host` and published as `ioc-scaling-enforcement-proxy-shadi-host`).
- `verification/`: the `verify` drivers and the OXP evidence helper.
- `ui/`: demo interface.

The CE is `demo-ce` ([README](https://github.com/cisco-eti/ioc-scale-cf-demo-ce/tree/main/demo-ce)): each content rule of `config/config.json` selects its `evidence`, and `OXP_API_URL` (set by the CF Compose) supplies runtime context. A test (`tests/demos/test_compose.py`) runs the Demo CE image with `config/config.json` and checks its structured startup log.

The sensitive-data patterns exclude fractional digits in calculator results such as
`3.3333333333333335`, while retaining compact/formatted card numbers, passports and
credential assignments. These are bounded demo rules, not production data classification.

### SHADi pre-call evidence

The custom messenger publishes a native SDK `a2a.message.sent` event and, as its child, the
pre-call `tool.started` that holds the text, before asking the trusted host to send. The host
forwards only the `a2a.message.sent` event ID, which is the `event.id` the SDK carries for Envoy,
plus the trace/span references to CF as `ioc.observe.event_id`. The CE reads that event from OXP
realtime the same way for both adapters. Local acceptance must identify the CE image being
tested, especially when using a newer candidate than the published `latest`.
