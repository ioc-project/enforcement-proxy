<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA A2A MAS

This is the proxy's **developer qualification harness**. For first-time platform
setup and a mediated request, start with the
[CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/).
Its NOA runtime, identities and Template CE are separate from this harness.
Follow the [workflow handoff](#switch-demo-workflows)
before switching; the platform container names and ports overlap.

## Envoy A2A JSON response gate

[ADR 0053](../../../docs/decisions/0053-sdk-agent-output-response-authorization.md)
authorizes requests before execution and SDK-backed responses before delivery. Envoy
holds the response and sends the original request references and caller/callee IDs with typed A2A and RESPONSE. The compatible Demo CE reads the causally selected server `topology.node.completed`
and evaluates `agent.output` using `a2a_response_output`. No response event is generated
by the proxy. The typed flow requires a CFN that forwards protocol and direction. Deploy a Demo CE with [typed response support](https://github.com/ioc-project/cognition-fabric/pull/201) alongside this plugin.

Protected NOA settings used for this qualification:

```dotenv
A2A_RESPONSE_ENABLED=true
A2A_RESPONSE_HOLD_TIMEOUT=20s
A2A_RESPONSE_MAX_CONCURRENT=32
CF_ENFORCEMENT_TIMEOUT=15s
CE_CONTEXT_WAIT=12s
```

The recorded NOA campaign below used the earlier response contract. Requalify the typed path with a compatible Demo CE before rollout.

The SDK telemetry/Collector/SCOPE pipeline must be running. Separate audit records retain
the same request SDK span and link by audit ID. [Current validation](../../../docs/validation/noa-sdk-agent-output.md)
covers the real NOA Compose flow, concurrent calls and response timeout/recovery.
Response authorization always fails closed. Only complete uncompressed JSON objects
are supported; SSE, compression, trailers, malformed/duplicate-key JSON and oversize
bodies are rejected. Receive expiry is enforced on the next encode callback. A stalled
peer is terminated by the finite native route/stream timeout (currently 240s for
controller-generated Compose routes), while content remains held.

`make demo name=noa adapter=envoy action=verify` includes
[`responses.py`](verification/responses.py) when this setting is enabled. Its four cases
use the real NOA A2A client, specialist execution counters and independent CFN audit
readback: both allowed, request blocked without execution, response blocked after
execution, and allowed again after policy restoration. The third case temporarily
adds a pair-scoped JSON content rule, restarts the same CE container/image and restores
the original JSON in `finally`. Do not run other policy-changing/outage tests concurrently.
For the deployment preceding the SCOPE service rename, set `SCOPE_API_SERVICE=oxp-api`
when running the outage verifier; the current default is `ioc-analytics-api`.

The older `noa_response_transport.py` campaign exercises ADR 0052's synthetic
response-publication profile and is not a qualification of this SDK-output path.
Use the real NOA campaign and the decision barrier below for the current implementation.

The decision-boundary regression uses actual Envoy with a controlled CF/Collector
fixture. It waits until the response `GetDisposition` is pending, asserts **zero raw
socket bytes**, then releases ALLOW/BLOCK (or lets the RPC time out). This separates
response withholding from request latency. It also covers upstream HTTP 103 and
four concurrent calls:

```sh
mkdir -p integration-results/response-barrier
(cd backend && CGO_ENABLED=0 GOOS=linux go build \
  -o ../integration-results/response-barrier/fixture ./tests/fixtures/responsebarrier)
python3 scripts/integration/noa_response_barrier.py \
  --fixture-binary integration-results/response-barrier/fixture \
  --plugin-image ioc-enforcement-sidecar:response-dev \
  --envoy-image '<qualified-local-Envoy-image-ID>' \
  --network ioc-scale-cf-deployment_default
```

The fixture architecture must match the selected Envoy image. Omit `--network` for
an isolated network (`--subnet` selects an explicit available address range).
The test-only negative control `--proxy-100-continue` must fail by observing an
informational response before the decision. Managed profiles explicitly suppress
informational forwarding and refuse qualification if a governed HCM enables it;
the Go filter cannot intercept `encode1xxHeaders`. This fixture is not real CFN/CE
or controller-containment qualification.

Historical ADR 0050 qualification on 2026-11-27 (before SDK-output migration): ten SCOPE/GetDisposition reuse cases, the full native
three-specialist flow, four native request/response cases with CFN readback and eleven
transport cases passed. Evidence directories under `integration-results/noa/`:
`noa-scope-response-1c2104d7-ce09-4319-b988-1eefafc142f5`,
`noa-clean-0deb370d-965d-4292-a1dd-fb11bbb0feba`,
`noa-response-gates-f2e10916-a654-45f4-a329-595f8c02e9a3`, and
`noa-response-transport-66590871be`. Initial transport runs exposed synchronous reply
reentrancy and the Go ABI's between-frame timer restriction; the final transport run
uses asynchronous replies from active callbacks and native stalled-stream termination.
The outage regression `noa-enforcement-fab09641-2581-48ea-9ecc-d463c1b85a99` also passed CFN/SCOPE fail-closed and recovery; its LLM-dependent sensitive delegation was explicitly skipped because the moderator declined to forward it. The deterministic native request case above passed. These are local Compose results, not production or Kubernetes qualification.

The same-day review fixes were requalified with the final Compose operator:
`noa-response-gates-2d137c3e-fa05-4c20-9c99-a50146efe925` passed all four real
request/response cases with the original policy restored. The complete flow
`noa-clean-3692b2d5-a300-4381-833a-e1d56a0d527d` reached all three specialists,
MCP and the LLM, with 279 Observe spans. Transport run
`noa-response-transport-8eb4b85636` passed all eleven cases. The durable barrier
passed nine cases with zero bytes while the response decision was pending; its
unsafe HTTP 103 control detected the actual leak. Use `make integration-response`
to repeat that independent barrier check. The separate
[Minikube campaign](../../mini-kube/noa/docs/validation.md) qualified both physical
request/response hops. Consolidated local evidence is in
`integration-results/noa-response-fixes-20261127/`.

CFN remained `sha256:e462738107171798eb86fad63b10b4b15d78fa7a7730b940406b8172f349e423`;
Demo CE remained `sha256:6fe9929742fe380d7f6e1c9fb94c59965e9e8c010ad7f90398d033cbaf15b9ba`.
Both use the existing 2026-11-24 `a5d8370` release. Proxy source remains authoritative
for this feature; updating the common Compose stack is unnecessary for this validation.

The [OpenShell Docker profile](openshell/README.md) adds `adapter=openshell` with
native NOA HTTP clients/UI, real sandboxes and an authenticated NVIDIA gateway.
Both adapters use the same running CF/SCOPE services and their external storage,
the same protected `.env`, canonical IDs and controller state. Only the adapter and
application runtime change. LLM December scope remains Proposed, not Accepted.

NOA uses the published moderator, three specialists and native MCP application
with AGNTCY Observe telemetry. Docker installs the selected adapter through the
[public runtime launcher](../../../scripts/runtime/run-enforcement-proxy-runtime.sh)
and its [single Compose recipe](../../../deployments/compose/enforcement-proxy-runtime/README.md).
The backend generates adapter routes, clusters, sidecar specifications, credentials and workload steering from native application connections
and a complete canonical identity artifact. See [ADR0044](../../../docs/decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md).

## Contract with the CF stack

Keep a sibling `cognition-fabric` checkout with its configured `.env`.
`DEMO_CFN_DEPLOYMENT_ROOT` overrides its path, including from a Git worktree.
The launcher validates [cf-contract.json](cf-contract.json) against the rendered
CF services, endpoints and SCOPE settings before starting anything. Set
`CACHE_ENABLED=false` in the CF env so repeated requests receive fresh evidence.
CF/SCOPE credentials and platform image settings remain in that checkout.

Audit records go directly to CFN through the adapters' existing `CF_ENFORCEMENT_*`
endpoint and authentication. A bounded volatile queue uses `AUDIT_QUEUE_CAPACITY`
(default 256) and `AUDIT_RPC_TIMEOUT` (default 2s). The proxy owns no audit database,
journal RPC, settings API or local readback service. CF/SCOPE storage remains external.

CFN supports Envoy and OpenShell middleware audit records. The proxy pins the
OpenShell extension from CFN PR #78 and preserves authorizations and linked response
observations. The opt-in verifier reads these records from CFN. Named native
[OpenShell campaigns](openshell/README.md) have separate local evidence; this
Docker NOA profile's complete current release matrix remains pending (`hck.2`).
There is no local persistence fallback.

The CFN audit checker selects the run's persisted records from CFN and validates
exact record IDs and contents through its independent readback API. Missing,
duplicate or changed records fail verification. Results are saved under
`integration-results/noa-cfn-audit-*`. Historical validation evidence describes
its dated runtime and does not qualify this direct-delivery architecture.

## Adapters

| Adapter | Application transport | Governed paths |
|---|---|---|
| Envoy | Native HTTP A2A, MCP and model connections | Outbound A2A/MCP/LLM; HTTP ingress remains unmediated |
| OpenShell | Native HTTP clients in NVIDIA sandboxes | Configured HTTP/1.x A2A/MCP/LLM egress; browser ingress remains unmediated |

Envoy uses the original application URLs as input. Its gateway joins per-process private isolated networks; MCP runs on its own
network rather than sharing the externally connected gateway namespace. Only the UI is an explicit
trusted ingress peer of `noa`. The controller derives the listener, routes, clusters,
SidecarSpec and steering. There are no demo Envoy YAML or preparer containers.

Both adapters preserve the ingress caller (`noa`) and moderator
(`noa-moderator`) as separate canonical agents.
The planner receiver belongs to the moderator; it does not get another agent ID.
Retired adapters are rejected explicitly; there is no transport fallback.

## Run

```sh
python3 -m venv .venv
. .venv/bin/activate
export PYTHON="$PWD/.venv/bin/python"
"$PYTHON" -m pip install -r demos/docker-compose/noa/requirements.txt
cp demos/docker-compose/noa/.env.example demos/docker-compose/noa/.env
chmod 600 demos/docker-compose/noa/.env
# Configure AI_GATEWAY_BASE_URL and AI_GATEWAY_API_KEY in the demo or CF env.
# Public CF modules require no build token; private application images need registry access.
make demo name=noa adapter=envoy action=doctor
make demo name=noa adapter=envoy images=local
make demo name=noa adapter=envoy action=verify
make demo name=noa adapter=envoy action=status
make demo name=noa adapter=envoy action=down
```

Run from the repository root and re-activate the environment in new terminals;
system Python installations may reject global `pip install` as externally managed.

Use `adapter=openshell` for the other adapter. `images=pull` acquires published
enforcement components; application wrappers and the UI still build locally.
The application base defaults to `ghcr.io/ioc-project/noa-trip-planner-a2a:latest`,
built from the [Cognition Fabric NOA sample](https://github.com/ioc-project/cognition-fabric/tree/main/samples/noa-trip-planner-a2a).
This default requires the image publication introduced by
[CF PR #189](https://github.com/ioc-project/cognition-fabric/pull/189).
Set `DEMO_MAS_IMAGE` to select another tag or digest from that repository.
Application wrapper builds use `--pull` and require the base image's `noa` user/group;
existing demo `.env` files must also update their `DEMO_MAS_IMAGE` value.

`build=false` reuses acquired images. `action=build` builds images without creating
a MAS. `doctor` and `config` validate inputs without printing interpolated secrets;
they do not qualify live enforcement.

With `bootstrap=yes` and no supplied identity artifact, `up` explicitly creates
CFN records once and captures the canonical IDs in
`.local/automatic/identities.json`. The agents have
owner-generated UUIDs verified against the exact created MAS; the MCP ID comes
from the actual registered MCP server. Workspace is always `default`.
Onboarding renders exact CE source/destination IDs into `ce-config.json` and writes
`mas-id` for the CE. The CE starts, is associated with that exact MAS, and only then
does public runtime enrollment qualify and start the governed workloads.

A provisioning receipt makes retries resume the same creation. An ambiguous
creation response stops rather than posting again or selecting by name. Recover
only that owned operation using `recover_mas_id=<exact-created-id>` with the same
env, adapter and output directory. Changing onboarding input requires an explicit
new operation; the launcher never silently adopts another MAS.

The backend does not query CFN to resolve names, URLs or IDs. Future changes to
owner identities, native connections or installation policy flow through its
reconciliation loop. CFN record deletion alone is not a watched runtime input:
the deployment owner must remove or replace its canonical identity configuration.

### Onboarding from the CFN UI (`bootstrap=no`)

For an existing MAS, export its complete canonical identity artifact using the
[identity schema](../../../deployments/compose/enforcement-proxy-runtime/identities.yaml.sample).
Use exact `compose:<project>/service:<service>` references from the demo context,
all agent IDs, the real MCP server ID and the provider destination ID. Names and
URLs are never identity joins. Both adapters accept `noa` as canonical caller and
`noa-moderator` as moderator, with the same complete artifact. OpenShell projects only the
moderator, specialists and MCP onto native sandboxes; browser ingress has no sandbox.

```sh
make demo name=noa adapter=envoy bootstrap=no
make demo name=noa adapter=envoy action=register-ce identity=/absolute/noa-identities.yaml
# Associate the demo CE with this exact MAS in the CFN UI.
make demo name=noa adapter=envoy action=attach identity=/absolute/noa-identities.yaml
```

For local validation, `identities.test.yaml` in this directory is ignored by Git.
It contains one MAS and its real owner-supplied identities; pass its absolute path
to `action=attach` for any adapter. Switching adapters keeps that selected file.

`attach` validates every required identity and renders CE inputs locally. It does
not infer missing IDs or select a MAS from the registry. Runtime calls fail closed
until the exact MAS has a working CE association.

### Switching adapters with one MAS

The canonical bootstrap output and ownership receipt are shared in
`.local/automatic`, independently of the selected adapter. Receipt v2 binds the
MAS, member IDs and exact workload references; a completed receipt never rewrites
`identities.json` or `mas-id` during an adapter switch. Both modes render the same
logical CE policy. An ingress rule in that policy does not add Envoy ingress
mediation: its caller forwards native HTTP to the moderator. OpenShell also leaves
browser ingress unmediated.

After building both application/adapter image sets, select the other adapter:

```sh
make demo name=noa adapter=openshell build=false
make demo name=noa adapter=envoy build=false
```

The launcher retains a supplied identity path across selections. With the default
bootstrap artifact it resumes the same creation receipt; with an external YAML
it renders the local setup from that file without creating CFN records. The
controller updates transport, credentials and workload steering. Caller,
moderator, specialist, MCP and provider IDs remain fixed.

### Developer-managed identity updates

The controller watches the selected identity file. When replacing a MAS in CFN,
the developer creates its records, supplies the new MAS/member/MCP/provider IDs
and replaces that YAML file. No new bootstrap or `attach` is needed for an update
to the already selected file. The controller retires the previous generated
identity, rebuilds adapter configuration and propagates the new IDs to the native
workloads before activating their new generation.

CFN deletion alone is not a watched input. Calls using a deleted MAS are still
subject to the CF enforcement response and the installation's failure posture.
The external CE association and its policy must also match the replacement MAS;
the adapter controller does not rewrite CE policy. Keep those developer-owned
management changes separate from verifying automatic workload propagation.

The demo retains the explicit `ioc-scale-demo-noa-*` container names from `main`,
including its applications, hosts and canonical runtime components. Display names
are independent of the canonical IDs and native Compose service keys.
The runtime controller is `ioc-scale-demo-noa-enforcement-operator`
inside the same Compose project, rather than a separate Docker Desktop stack.
The Docker UI resolves its API through Docker DNS as workload addresses change,
so a controller-driven API recreation does not require restarting the UI. Its
Nginx [dynamic upstream resolution](https://nginx.org/en/docs/http/ngx_http_upstream_module.html#resolve)
configuration is owned here, separately from the Minikube UI's Service endpoint.

The UI remains at http://localhost:18090 and
CFN UI at http://localhost:9001. `down` retires this enrollment and stops its NOA
workloads, retaining platform services, databases and volumes. `cf-start` lets the
existing adapter connection recover; it does not restart an adapter manually.
`reset` explains CFN audit ownership without deleting records or other data.

## Switch demo workflows

The following handoff is for the **Docker deployment workflows**, not CF's separate
source-development mode. Use the same configured CF checkout, environment and project
selection that started the services. Preserve its credentials and data volumes.

**One owner at a time.** The workflows share CF container names, platform ports and,
by default, the `ioc-scale-cf-deployment` Compose project. Different NOA ports do not
isolate them. Stop the active MAS through its owning launcher, then stop the shared
platform before the other workflow recreates it with its own CE and telemetry
configuration. Coordinate this interruption with other users of the stack.

### CF quickstart to proxy harness

From the **CF checkout that started the quickstart**:

```sh
task noa:down
task deploy:down
```

Wait for the foreground NOA task to exit. In the proxy checkout, complete the
[harness setup](#run), then run its `doctor`, `up` and `verify` sequence.
Do not also run `task deploy:up`: the harness starts its selected CF/SCOPE overlay
itself.

### Proxy harness to CF quickstart

From the **proxy checkout that owns the active demo**:

```sh
make demo name=noa adapter=envoy infra=docker action=down
```

Use `adapter=openshell` instead if that is the active installation. This retires
the proxy enrollment and stops its NOA workloads; it **leaves CF/SCOPE running**.
Then, from the **configured CF checkout used by that harness**:

```sh
task deploy:down
```

Resume the [CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/)
with its documented CE/platform settings and saved sample identities, or onboard
the sample if it has not been registered. Do not reuse the harness's MAS merely
because both applications are named NOA. Check the intended CE association in CF.

These teardown commands preserve volumes. Do not use `down -v`, delete databases,
or prune Docker to switch workflows. If a container or port is still occupied,
identify its owning project with `docker ps -a` and stop it through that workflow;
do not remove unrelated resources. Stop any Kubernetes port-forward terminals that
publish the same UI/platform ports before starting a Docker demo.

Switching **Envoy/OpenShell within the proxy harness** is different: it preserves
that harness's MAS and IDs. Follow the [adapter-switching guide](#switching-adapters-with-one-mas),
including image builds and the selected adapter's verification prerequisites.

## Verification and evidence

### Docker address-pool exhaustion

If startup reports `all predefined address pools have been fully subnetted`, it
cannot create the isolated workload networks. This is a Docker host capacity
failure, not an authorization result. Inspect existing resources before retrying:

```sh
docker network ls
docker ps -a
docker network inspect <candidate-network>
```

Retire old demos through their owning launcher first. Remove only networks you
have confirmed are no longer needed, or explicitly authorize `docker network
prune` for the whole host. Even an unused network may be expected by a stopped
stack. Do not delete database volumes to solve address-pool exhaustion. Retry
`up`, then `verify`; startup alone does not establish enforcement.

### Acceptance

Run `action=verify` after startup; native telemetry, real CF/CE decisions and
independent execution counters remain part of acceptance. Audit assertions read
the canonical identity artifact and compare MAS, source and destination IDs.
Live validation must record its exact images, IDs and results separately. Docker
and [Minikube](../../mini-kube/noa/README.md) have independent application,
onboarding, verification and native setup files.

After local image builds, the isolated UI rollover regression can run without CFN:

```sh
NOA_DOCKER_UI_DNS_TEST=1 python3.12 -m unittest tests.demos.test_ui_discovery
```

It uses `ioc-noa-demo-ui:dev` and `ioc-operator-docker:dev`; select custom built
refs through `NOA_DNS_UI_IMAGE` and `NOA_DNS_PYTHON_IMAGE` when needed. The test
forces the API onto another IP, occupies the obsolete address, and checks health,
request paths/body and an unchanged UI process. Its temporary network and test
containers are removed afterward.

## Telemetry and events

The MAS exports AGNTCY Observe telemetry to `OTLP_HTTP_ENDPOINT=http://otel-collector:4318` as the original input.
Envoy rewrites the effective endpoint through exact certificate-bound gateway controls; SDK TLS
settings use that process's generated credentials. Other adapters retain their documented transport.
The collector configuration in [config/telemetry/otel-collector.yaml](config/telemetry/otel-collector.yaml)
sends traces, metrics and logs to ClickHouse, and the logs also to the event exporter.
The exporter normalizes them into realtime client events and POSTs those that match
[config/telemetry/event-rules.yaml](config/telemetry/event-rules.yaml) to `http://ioc-scale-cf-demo-ce:18000/events`.
Delivery is best effort and not durable. Envoy and the UI publish nothing to SCOPE.

The native HTTP stream includes A2A, LLM, MCP, tool and topology events.

On startup the launcher applies [otel-logs-compat.sql](config/telemetry/otel-logs-compat.sql) after
the collector and ClickHouse are up. It derives `otel_logs.EventName` from
`LogAttributes['event.name']`, which the published SCOPE topology API reads. The migration
is idempotent and does not alter application events. Use the full Observe session ID,
including its `noa-trip-planner-mas_` prefix, for topology queries.

## What `verify` proves

`action=verify` runs the drivers below and writes their evidence under
`integration-results/noa/<run>/evidence.json`. These descriptions state the current
assertions; a successful run requires checking each driver's result and any reported skips.

- **`envoy`:** [`verify.py`](verification/verify.py) checks the UI-to-moderator flow,
  delegation to all three specialists, real MCP/LLM execution and native Observe telemetry
  in ClickHouse. [`enforcement.py`](verification/enforcement.py) requests a sensitive
  delegation, checks CF BLOCK and unchanged specialist execution evidence when the moderator
  forwards it, then checks a neutral allowed control and specialist non-execution during
  CFN/SCOPE outages. If the LLM refuses to delegate all sensitive wordings, the driver reports
  that content case as skipped. [`sdk_events.py`](verification/sdk_events.py) separately
  asserts five event-backed cases: neutral MCP ALLOW, credential-export and personal-data
  MCP BLOCKs, neutral model-request ALLOW and credential-export model-request BLOCK.
  It checks client results and audit dispositions/invocation states.
- **`openshell`:** [`verify_openshell.py`](verification/verify_openshell.py)
  checks native sandbox isolation, A2A/MCP/model ALLOW/BLOCK, independent execution
  counters, committed CFN authorization/response pairs and opted-in outages.
  See the [OpenShell guide](openshell/README.md) for its independent model counter
  and outage prerequisites. A readiness check alone is not a qualification pass.

## Layout

- `compose/`: native application topology, common CF/SCOPE integration and one adapter overlay.
- `config/`: onboarding metadata, CE rules and native telemetry settings.
- `runtime/`: derived Envoy application images, Observe integration and execution receipts.
- `bootstrap/`: explicit CFN provisioning and exact-ID recovery receipts.
- `verification/`: enforcement, telemetry and canonical identity assertions.
- `ui/`: the existing NOA trip planner interface.
- `.local/`: ignored captured identities, rendered CE inputs and private runtime state.

The sensitive-data patterns exclude fractional calculator digits while retaining
card numbers, passports and credential assignments. These are bounded demo rules.

### CF/SCOPE deployment migration

The managed stack uses the SCOPE CF integration API, event exporter and normalization
worker. Follow the [image selectors and migration notes](../../../docs/dependencies.md#scope-cognition-fabric-integration)
when upgrading an existing installation. Docker demos require CF #139; retain
existing persistent data and CE callback rules.
