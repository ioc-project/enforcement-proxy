<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA A2A MAS

## Envoy A2A JSON response gate

[ADR 0051](../../../docs/decisions/0051-sdk-agent-output-response-authorization.md)
authorizes requests before execution and SDK-backed responses before delivery. Envoy
holds the response and sends the original request references with an explicit response
phase. The compatible Demo CE reads the causally selected server `topology.node.completed`
and evaluates `agent.output` using `a2a_response_output`. No response event is generated
by the proxy. CFN and SDK code/images are unchanged; Demo CE must be built from the
updated `cognition-fabric/samples/demo-ce` module and deployed alongside the new plugin.

Protected NOA settings used for this qualification:

```dotenv
A2A_RESPONSE_ENABLED=true
A2A_RESPONSE_HOLD_TIMEOUT=20s
A2A_RESPONSE_MAX_CONCURRENT=32
BOUNDARY_ACTIVITY_ENABLED=false
CF_ENFORCEMENT_TIMEOUT=15s
CE_CONTEXT_WAIT=12s
```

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

The older `noa_response_transport.py` campaign exercises ADR 0050's synthetic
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
All three flavors use the same running CF/SCOPE services and their external storage,
the same protected `.env`, canonical IDs and controller state. Only the adapter and
application runtime change. LLM December scope remains Proposed, not Accepted.

NOA uses the published moderator, three specialists and native MCP application
with AGNTCY Observe telemetry. Docker installs the selected adapter through the
[public runtime launcher](../../../scripts/runtime/run-enforcement-proxy-runtime.sh)
and its [single Compose recipe](../../../deployments/compose/enforcement-proxy-runtime/README.md).
The backend generates adapter routes, clusters, sidecar specifications, SHADi
membership, credentials and workload steering from native application connections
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

CFN supports Envoy, SHADi and OpenShell middleware audit records. The proxy pins the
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
| SHADi | Application IPC with generated trusted sender/receiver hosts | Ingress and A2A; experimental native MCP `tools/call`; LLM remains direct |
| OpenShell | Native HTTP clients in NVIDIA sandboxes | Configured HTTP/1.x A2A/MCP/LLM egress; browser ingress remains unmediated |

Envoy uses the original application URLs as input. Its gateway joins per-process private isolated networks; MCP runs on its own
network rather than sharing the externally connected gateway namespace. Only the UI is an explicit
trusted ingress peer of `noa`. The controller derives the listener, routes, clusters,
SidecarSpec and steering. There are no demo Envoy YAML or preparer containers.

All three adapters preserve the ingress caller (`noa`) and moderator
(`noa-moderator`) as separate canonical agents.
The planner receiver belongs to the moderator; it does not get another agent ID.
For SHADi, the controller generates transport peers and credentials, verifier configuration
and IPC wiring. Native host role/executor declarations remain application topology.
There is no owner-maintained SHADi registry or credential generator.
The fork-backed MCP sender remains an experiment; there is no universal MCP
receiver gate, MLS or non-bypassability claim.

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

Use `adapter=shadi` or `adapter=openshell` for the other adapters. `images=pull` acquires published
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
URLs are never identity joins. All three adapters accept `noa` as canonical caller and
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
mediation: its caller forwards native HTTP to the moderator, while SHADi governs
that edge through its trusted host.

After building both application/adapter image sets, select the other adapter:

```sh
make demo name=noa adapter=shadi build=false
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
The historical results below describe their dated implementation and do not
qualify the ADR0044 migration. New live validation must record its exact images,
IDs and results separately. Docker and [Minikube](../../mini-kube/noa/README.md)
have independent application, onboarding, verification and native setup files.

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

With Envoy the stream includes native A2A, LLM, MCP, tool and topology events. With
SHADi the custom messenger publishes source-side `a2a.message.sent` and pre-call tool events
before authorization. The hosts carry the A2A transport; a native `a2a.message.received`
event is not required by the SHADi verification driver.

On startup the launcher applies [otel-logs-compat.sql](config/telemetry/otel-logs-compat.sql) after
the collector and ClickHouse are up. It derives `otel_logs.EventName` from
`LogAttributes['event.name']`, which the published SCOPE topology API reads. The migration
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
  CFN/SCOPE outages. If the LLM refuses to delegate all sensitive wordings, the driver reports
  that content case as skipped. [`sdk_events.py`](verification/sdk_events.py) separately
  asserts five event-backed cases: neutral MCP ALLOW, credential-export and personal-data
  MCP BLOCKs, neutral model-request ALLOW and credential-export model-request BLOCK.
  It checks client results and audit dispositions/invocation states.
- **`shadi`:** [`verify_shadi.py`](verification/verify_shadi.py) checks the positive UI,
  three-specialist, MCP/LLM and telemetry flow, independent execution counters and linked
  sender authorization/reply records for four ingress/A2A routes and three MCP routes.
  [`enforcement.py`](verification/enforcement.py) invokes the application's existing observed
  delegation tool directly with sensitive content, asserts a real configured CE BLOCK and
  no schedule-agent execution, then checks a neutral allowed control. It stops CFN and SCOPE
  and briefly suspends the managed verifier process, asserts no specialist execution,
  and restores each dependency without restarting controller-owned workloads.
  [`mcp_shadi.py`](verification/mcp_shadi.py) asserts one allowed document read and two
  content-based MCP denials, linked observations and destination logs showing only the
  allowed tool call. Current drivers do not arm dispositions per trace. LLM execution
  stays outside SHADi authorization.

### ADR0044 migration checks (2026-11-03)

The Docker suites covered 119 cases with two optional/platform skips; two launcher
timeouts under build load passed unchanged on a focused rerun. All 56 deployment
and 98 tooling tests passed. Native Minikube passed 97 cases with two live opt-ins
skipped, including rendering both adapters with the Docker demo directory absent.
Both independently owned UIs passed 15 tests, lint and production builds. Derived
application images passed 22 SHADi tests and one Envoy test. Backend race tests,
build and vet passed; Rust passed 39 workspace tests, formatting and Clippy.

Docker Envoy acceptance passed on 2026-11-02: three-specialist MCP/LLM execution,
real CE denial and neutral control, CFN/OXP outages and five SDK event cases.
The corresponding runs are `noa-clean-5facb1ee-e1f2-4c32-8916-370c30713fea`,
`noa-enforcement-c0ed5b1c-351f-4f03-8f7e-2f517b090047` and
`noa-sdk-events-dd29b134-db29-489f-82c5-2d4adbd89c4e` under `integration-results/noa`.

Fresh Docker SHADi acceptance passed on 2026-11-03 with rebuilt operator and host
images: three-specialist execution (26.53 seconds, 76 Observe spans and seven
linked audit pairs), sensitive delegation denied with no destination execution,
neutral control allowed, CFN/OXP/verifier failures closed and recovered, and native
MCP allow plus two content denials with no forbidden destination effects. Evidence:
`noa-clean-8caebc54-b8c3-47d6-ab01-a6a44a6d6ab3`,
`noa-enforcement-d8a22590-2608-4141-8bfc-c50cc12adcfa` and
`mcp-shadi-7ca3a1fea7ff4ad8b25a8584e10583fd` under `integration-results/noa`.
These Docker runs do not establish native Kubernetes runtime acceptance.

Real Docker onboarding was also compared directly against `cfn_mgmt`: the exact
MAS IDs, all agent IDs, actual MCP resource IDs and CE associations matched both
adapters' identity artifacts (five Envoy agents and six SHADi agents, including
the distinct ingress caller). The read-only comparison did not add runtime CFN
lookup. Local evidence is `.local/qualification/{envoy,shadi}-database-identities.json`.

The first real startup attempts exposed mixed component platforms, shared-network
hostname assumptions in the generic process fence, and eager MCP discovery before
backend readiness. Corrections use native component platform facts, private
process identity with a fresh nonce and staged receiver readiness. A failed SHADi
positive run (`noa-clean-63871605-1d5d-4478-b1b3-8ebeffd67ff8`) also exposed
channel cleanup rechecking expired admission after completed work. Terminal cleanup
now preserves the result and rejects further requests; the regression was reproduced
before the fix and the fresh passing evidence above remains separate from that failure.

### OpenShell external-identity Docker qualification (2026-11-09)

Local qualification of PR #373 used revision `847930f` plus the live fixes in this
change, real CF/CE/OXP and an independently counted receiver forwarding synthetic
requests to the authorized LLM provider. Both owned `bootstrap=yes` and external
`bootstrap=no`/`register-ce`/`attach` passed the complete 12-case OpenShell suite:
native flow, concurrent A2A, A2A/MCP/LLM content denial, alternate-route denial,
middleware outage and CF outage, with fresh positive recovery controls.
The external path preserved the owned provisioning artifacts, created no external
provisioning receipt and left MAS/agent/MCP registry counts unchanged at bootstrap.

Deleting an owned native sandbox suspended admission, then caused all five UUIDs
to be replaced and qualified with unchanged canonical IDs. The live middleware
rejected a retired UUID with `PermissionDenied: unregistered sandbox` using a
valid gateway-signed supervisor credential. This is live rejection evidence,
separate from the offline gate tests.

An atomic replacement of the selected external YAML swapped the existing schedule
and itinerary agent IDs. After explicit CE policy rendering, a fresh native
generation passed a positive CF/CE/OXP flow with that mapping. Restoring the
original YAML produced another qualified generation without onboarding or attach.
The corresponding snapshots are `atomic-changed.json` and `atomic-restored.json`
in the evidence index directory.

Direct public adapter switches OpenShell → Envoy → SHADi preserved the same MAS
and all six canonical workload bindings, verified against the actual container
environments. Envoy passed its positive, policy/outage and SDK MCP/LLM suites;
SHADi passed its positive, policy/outage and native MCP suites, including proof
that blocked MCP calls never reached the destination. SHADi LLM calls retain the
documented direct-provider coverage and are not claimed as SHADi-governed here.
The first Envoy attempt failed because Docker Desktop resolved the host receiver
to an unroutable IPv6 address. Repeating with its IPv4 address, verified from the
sidecar, passed without weakening enforcement. Named suite directories and
`envoy-canonical-proof.json`/`shadi-canonical-proof.json` are listed in the index.
The final switch back to OpenShell passed a fresh native positive flow against
the direct real provider, without the qualification receiver. The original YAML
and owned artifacts remained intact; final MAS/agent/MCP counts matched those
before external attachment. See `final-direct-provider.json` and
`registry-counts-final.txt`.

The local evidence index is
`integration-results/noa/live-20261109-847930f/campaign.json`; full suites are
`openshell-f1a52f9e1d4c481298c807db44f97b84` (owned) and
`openshell-77ee7c26a424461497e54657bce5b491` (external). Disk pressure prevented a
complete Rust operator rebuild. Its qualification image combines an immutable
published base with verified unchanged Rust sources, the freshly compiled Go
operator, current helper and verified official OpenShell CLI. The source patch,
base digest and hashes are recorded in `operator-build-provenance.json`; this is
an incremental local qualification image, not a release attestation. Other reused
components likewise require unchanged-source evidence. Audit mode was `INTERNAL`;
this run does not qualify the separate CFN audit-ingestion change in PR #372.

### Current main-based Docker qualification (2026-11-03)

The Docker Desktop environment was fully pruned, then application, proxy,
operator, Envoy/WASM, SHADi and native MCP images were rebuilt from the source
merged by adapter PR #365 (`main` merge `40ca760`, identical source tree to
`ccad4a2`). The controller uses `ioc-scale-demo-noa-enforcement-operator`.

The real `bootstrap=no` startup created zero MAS, no identity artifact and no
provisioning receipt. Explicit bootstrap then created exactly one MAS
`efd7908f-f953-4052-97f2-8435801b1c3f`. Four complete real CFN/CE/OXP campaigns
passed: bootstrap Envoy, bootstrap SHADi, explicit-YAML SHADi and explicit-YAML
Envoy. All six native workload identities matched the exact registered MAS,
agent and MCP records. Both adapters retained the same MAS/member IDs; the
single ignored `identities.test.yaml` stayed byte-identical across selection.
Each campaign verified the three specialists, native MCP/LLM operations,
content BLOCK and neutral ALLOW controls, fail-closed dependencies and the
adapter's supported SDK/MCP cases.

The fresh Envoy watcher test deleted that MAS, manually onboarded replacement
`dc2cde86-c62f-4ed7-8c5b-34255e0e8453` and atomically replaced the same YAML.
Automatic propagation updated all six workloads without bootstrap, re-enrollment,
controller/UI restart or installation-environment changes. Requests during the
deleted-MAS interval failed closed without specialist execution. The separately
managed external CE policy was updated, and a complete follow-up campaign passed;
41 real audit records used only the replacement's canonical IDs. The equivalent
SHADi lifecycle also passed: replacement MAS
`fef9a31e-c622-47a1-9832-e46b997c8374`, six propagated workload identities and
52 real audit records with the replacement IDs. Its automatic propagation was
verified before any explicit CE action. A subsequent explicit `attach` refreshed
the CE for the replacement MAS and the full SHADi campaign passed. Reapplying
unchanged CE inputs retained both the CE container and its process start time.

One initial SHADi campaign failed its healthy verifier-control request after OXP
recovery: CFN/CE logs identified `Cognition Store read failed` although containers
were healthy. The failed campaign is retained. Qualification now waits, within
the existing recovery bound, for current controller qualification, six healthy
workloads and a read-only Cognition Store query before advancing. It neither
replays business operations nor extends decision budgets. Subsequent complete
SHADi bootstrap and YAML campaigns passed. The real UI DNS rollover test also
passed without restarting the UI process.

The final demo suite passed 271 tests with four skips; 18 affected shared
tooling/deployment tests also passed. Live CE content-change/idempotence and
UI DNS rollover checks passed. Minikube operator packaging now uses the current
minimal identity helper from the public build target; its live cluster acceptance
remains pending.

Current evidence and preserved failure logs are indexed under
`.local/qualification/docker-current-20261103T132448Z/summary.json`.
Live Minikube qualification remains separate and has not run in this phase.

### Historical single-MAS adapter switching validation (2026-11-03)

One fresh bootstrap created MAS `8a9062f7-70a8-44d4-b02e-e4764ccace6c` with
the caller, moderator, three specialists, provider and actual registered MCP
server. Envoy and SHADi then ran against that same MAS. The default canonical
JSON stayed byte-identical through the bootstrap switch. After selecting the
single `identities.test.yaml`, SHADi → Envoy → SHADi retained its absolute path
and bytes without resupplying IDs or creating CFN records.

Every switch compared all six native workloads' MAS/member IDs and default
workspace with the owner artifact and exact CFN management records. The logical
CE policy, controller container and CE container stayed unchanged. The two older
registered MAS were retained; only the initial bootstrap added a record.

All four full real CFN/CE/OXP campaigns passed: bootstrap Envoy, bootstrap SHADi,
YAML-selected Envoy and YAML-selected SHADi. Each exercised native positive
execution, content BLOCK and neutral ALLOW controls, fail-closed dependencies and
the adapter's supported SDK/MCP cases. The evidence index is
`.local/qualification/unified-adapters-20261103/summary.json`. Final YAML switch
positive runs are `noa-clean-eee2c16a-7a70-4501-8573-8095760a18b5` (Envoy) and
`noa-clean-c568492e-01ea-4951-b9ca-823f4d895d7e` (SHADi).

The final demo suite passed 260 tests with three skips; application image checks
passed five Envoy and 26 SHADi tests. The HTTP caller preserves request bytes,
trace propagation and downstream results without replaying failed operations.
This unification changes only the Docker demo and its launchers/tests; generic
backend identity handling and the separate Minikube topology remain unchanged.

### Historical interrupted shared-YAML lifecycle (2026-11-03)

The developer-managed SHADi test deleted the shared MAS above, created a new MAS
`edf7ffc2-64ac-44d5-a784-2f52996c6526` and atomically updated the same
`identities.test.yaml`. Without bootstrap or runtime re-enrollment, the watcher
propagated the new MAS/member IDs to all six native workloads. The controller,
installation environment and UI container stayed unchanged. During deletion,
requests failed closed without moderator or specialist execution. Real audits
and a complete positive application run then used the new canonical IDs.

The complete repeat qualification is not yet closed: the first campaign passed
policy and outage checks but failed its dedicated MCP check. A later campaign
passed the positive flow and then failed while containers were being recreated
(`docker exec` exit 137). Controller logs show Docker API deadlines and invalid
daemon identity reads causing suspension; these results do not establish an OOM.
Failed logs and propagation evidence are retained under
`.local/qualification/unified-adapters-20261103/watcher-current-shadi/`.
Verification now waits for current controller qualification and six healthy
workloads after restoring each fault, without replaying business operations.
Repeating this lifecycle with the unified YAML on Envoy remains pending.

### Historical separate-MAS Docker validation (2026-11-03)

Fresh Docker Desktop validation used real CFN, Demo CE, OXP, published NOA
applications and locally rebuilt enforcement components. The local evidence index
is `.local/qualification/docker-20261103/summary.json`; each of its six scenarios
has three successful drivers under `integration-results/noa`.

| Setup | Envoy | SHADi |
|---|---|---|
| `bootstrap=no` platform only | No MAS or identity receipt created | Existing MAS unchanged; no identity receipt created |
| Explicit bootstrap | Full positive, policy, outage and SDK campaign passed | Full positive, policy, outage and native MCP campaign passed |
| Empty onboarding output, owner YAML and `attach` | Existing MAS/IDs preserved; full campaign passed | Existing MAS/IDs preserved; full campaign passed |
| Developer deletes/recreates MAS, then replaces selected YAML | New IDs propagated; full campaign passed | New IDs propagated; full campaign passed, including UI recovery without restart |

Both deletion intervals failed closed with no specialist execution; SHADi also
prevented moderator execution. These are CF enforcement results, not CFN registry
watching. Canonical MAS, agent, MCP and provider IDs were compared to exact
management records. Replacement preserved the other registered MAS. Owner YAML
updates changed all native workload IDs without changing the installation env or
controller container. External CE association and policy were managed separately.

The final Envoy replacement runs are
`noa-clean-6cbc7bc6-a9a9-4665-a4d1-3a928a9735ef`,
`noa-enforcement-b5af6192-22ca-4c60-960c-e884165f5456` and
`noa-sdk-events-84c08eda-d525-47ba-ba8a-bbb7d6115e8f`.
The final SHADi replacement runs are
`noa-clean-1312664c-affc-4ba1-8955-2e2e24977cf5`,
`noa-enforcement-42e979b5-7981-4f77-ba87-ea067dbeba98` and
`mcp-shadi-c3e22c3868b940e0aa9397837efb794f`.

An earlier SHADi replacement exposed static DNS resolution in the Docker UI:
the API was healthy at a new address, but Nginx retained its obsolete IP and
returned 502. The failed runs `noa-clean-7cd406e0-f17d-429f-a9c7-3a483860516a`
and `noa-enforcement-077b2d92-796c-41d7-b83d-e6951b10adf2` remain evidence.
Dynamic upstream resolution passed a real Docker regression after failing before
the fix, with the obsolete address deliberately occupied. The repeated live
SHADi replacement then recovered health and business traffic without restarting
the UI or controller. The final demo suite passed 253 tests with three skips,
including the explicit Docker DNS regression.

Controller naming is supplied by adapter commit `02dab90`. The later
Kubernetes-only retirement commit `9a3e2fa` passed operator race tests, vet and
build; it does not change the Docker reconciliation path. These Docker runs do
not qualify native Kubernetes retirement or a native AMD64 full-demo deployment.

### Historical local-image qualification (2026-10-28)

Both public Compose verification commands passed again after the review fixes,
with process-specific execution receipts and request-correlated CF/OXP failures.
SHADi also passed the then-current classified verifier-outage check and native MCP cases.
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
the guard refresh on 2026-10-27, with the gateway UID correction recorded for that run. Envoy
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
The [Demo CE README](https://github.com/ioc-project/cognition-fabric/tree/main/samples/demo-ce)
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

- `compose/`: native application topology, common CF/SCOPE integration and one adapter overlay.
- `config/`: onboarding metadata, CE rules and native telemetry settings.
- `runtime/`: derived Envoy/SHADi application images, Observe integration and execution receipts.
- `bootstrap/`: explicit CFN provisioning and exact-ID recovery receipts.
- `verification/`: enforcement, telemetry and canonical identity assertions.
- `ui/`: the existing NOA trip planner interface.
- `.local/`: ignored captured identities, rendered CE inputs and private runtime state.

The sensitive-data patterns exclude fractional calculator digits while retaining
card numbers, passports and credential assignments. These are bounded demo rules.

### SHADi pre-call evidence

The custom messenger publishes a native SDK `a2a.message.sent` event and, as its child, the
pre-call `tool.started` that holds the text, before asking the trusted host to send. The host
forwards only the `a2a.message.sent` event ID, which is the `event.id` the SDK carries for Envoy,
plus the trace/span references to CF as `ioc.observe.event_id`. The CE reads that event from SCOPE
realtime the same way for both adapters. Local acceptance must identify the CE image being
tested, especially when using a newer candidate than the published `latest`.

### CF/SCOPE deployment migration

The managed stack uses the SCOPE CF integration API, event exporter and normalization
worker. Follow the [image selectors and migration notes](../../../docs/dependencies.md#scope-cognition-fabric-integration)
when upgrading an existing installation. Docker demos require CF #139; retain
existing persistent data and CE callback rules.
