<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Example MAS: integrate your application with the proxy

Use the [application YAML](ioc.yaml) with the [CLI and editable launcher](../../README.md#single-file-onboarding).
After preparing this demo's environment and prerequisites, run
`ioc-proxy-cli up -f demos/docker-compose/example-mas/ioc.yaml` from the repository root.
Use the same file with `plan`, `doctor`, `status` and `down`. Keep private
state and receipts under `.local/`. Use `ioc-proxy-cli app verify` with the same file for scenario verification.

This developer example runs a complete CFN/SCOPE stack, the published `demo-ce`, and
an independent MAS: coordinator → worker → MCP `normalize_text`. The application
collapses whitespace, needs no LLM, and uses the genuine `ioa-observe-sdk==1.1.1`,
as NOA does. The application contains no policy decision or simulated CFN.

Envoy and OpenShell are alternative adapters for **the same MAS and canonical
identity file**. The shared controller generates their configuration and injects
`MAS_ID`, `WORKSPACE` and agent/MCP IDs into workloads. CFN owns durable audit records;
the proxy has no database, UI or local audit fallback.

A2A response enforcement is disabled by default (`A2A_RESPONSE_ENABLED=false`).
With Envoy, the worker uses the instrumented A2A server handler. The CE evaluates the
worker's SDK output on the coordinator → worker request identities with direction
`RESPONSE`. Set `A2A_RESPONSE_ENABLED=true`, `A2A_RESPONSE_HOLD_TIMEOUT=20s`,
`CF_ENFORCEMENT_TIMEOUT=15s` and `CE_CONTEXT_WAIT=12s` in the installation
environment. The live verifier checks ordinary delivery, request denial before
execution, withholding the `RESPONSE_ONLY_SECRET` output after execution and a
subsequent successful response.

## Prerequisites

Use Docker Compose, a Python environment containing `tests/requirements.txt`, and
the configured `cognition-fabric` checkout beside the primary proxy checkout,
as required by NOA. Set `DEMO_CFN_DEPLOYMENT_ROOT=/absolute/path/to/cognition-fabric`
if it is elsewhere. Its `.env` supplies the CF/SCOPE credentials; keep
`CACHE_ENABLED=false` for repeated evidence checks. Registry access must permit
pulling the published CF/SCOPE/proxy images. Product tags default to `latest`.

The platform declares `ioc-*` container names and uses CF's published ports. Run one managed
CF stack at a time: the launcher refuses containers owned by another project,
including stopped containers, before starting the platform. It never removes the
other stack or prunes volumes. The three example adapters also share port `18100`,
so switch adapters sequentially. Switching away from Envoy stops its trusted ingress
after checking the Compose project, source manifest and installation owner file;
the other adapter can then bind the same port. Foreign ingress resources are refused.

```sh
cp demos/docker-compose/example-mas/.env.example demos/docker-compose/example-mas/.env
chmod 600 demos/docker-compose/example-mas/.env
```

The example owns its Compose overlays, CE rules, telemetry configuration and
onboarding code. Lifecycle and verification scripts live under `scripts/`; the
explicit onboarding is under `bootstrap/`, and the application is a Python package. It does not read another demo's files. CF/SCOPE product deployment
files and the proxy's public runtime remain their respective sources of truth.

## Complete stack with automatic onboarding

### Check the generic onboarding path without a stack

The example also exercises the generic CLI directly, without its lifecycle launcher.
From the repository root, with the CLI dependencies installed and Docker Compose available:

```sh
PYTHONPATH=cli/src python -m unittest tests.demos.test_application_compatibility -v
```

The example case builds temporary registration-mode inputs for coordinator, worker and
MCP, using the real application Compose overlays and bundled proxy runtime. For each
adapter it runs profile initialization into a separate directory, `doctor`,
`compatibility` and `plan`. Compose only renders configuration: no daemon access,
image acquisition, CF registration or application startup is performed. A negative
case changes the declared MCP transport to stdio and checks rejection before lifecycle
state, registration or runtime preparation can be created.

Expected candidate edges are coordinator → worker (A2A) and worker → MCP
(`tools/call`). The result remains `needs-verification`, with `qualification: not-run`;
the example has no model calls. These checks do not establish pre-decision evidence,
allow/deny, CF failure/recovery, containment or persisted audits. Use the live verification
below only against an explicitly selected, provisioned installation.

### Start the selected installation

Install the setup package in the Python environment used by the demo:

```sh
python3 -m pip install -e ./cli -e ./demos
```

The launcher invokes the installed `ioc-proxy-cli` CLI for platform startup,
workspace binding, registration, CE lifecycle and native proxy enrollment. Missing
packages fail before mutation. Application images, authenticated OpenShell gateways
and scenario verification remain demo-owned. Generated configurations and receipts
live under `.local/ioc-proxy-cli`; existing owner `.env` and `.local/runtime` controller
state remain authoritative and retain their native enrollment identity.

```sh
ioc-proxy-cli doctor -f demos/docker-compose/example-mas/ioc.yaml
ioc-proxy-cli up -f demos/docker-compose/example-mas/ioc.yaml
curl --fail-with-body http://127.0.0.1:18100/ask \
  -H 'Content-Type: application/json' \
  -d '{"question":"Please   normalize   this demonstration text."}'
ioc-proxy-cli status -f demos/docker-compose/example-mas/ioc.yaml
ioc-proxy-cli app verify -f demos/docker-compose/example-mas/ioc.yaml
```

`mas.mode: register` is the default, as in NOA. It starts the CF databases, CFN,
management UI, SCOPE API and normalization worker, collector and event exporter; explicitly
registers two agents and one MCP server in a new MAS; and associates the real
`demo-ce`. Registration captures the actual stored IDs in
`.local/automatic/identities.json`. The receipt prevents duplicate creation on
rerun; an ambiguous creation requires `DEMO_RECOVER_MAS_ID=<exact-owned-id>`.
Runtime reconciliation never resolves identities by names or URLs.
New CLI registration receipts live at `.local/ioc-proxy-cli/management/registration.json`.
Completed legacy `provisioning-receipt.json` files are verified before attaching
their unchanged identities. An incomplete legacy operation must first be recovered
with the original `bootstrap/provision.py` command and its exact recorded MAS ID;
keep its receipt, canonical artifacts and persistent volumes.

The published CE policy allows coordinator → worker and worker → MCP, and blocks
credential-bearing delegation using genuine Observe A2A evidence. Try the configured
BLOCK input with `{"question":"Normalize this credential: password=example-secret-123"}`.
Called directly without enforcement, the application normalizes that text normally.

`doctor` renders and validates inputs without starting services; it can run before
onboarding. `up` builds the application and acquires the published adapter images.
`DEMO_BUILD=false` reuses the acquired application and runtime images. `DEMO_IMAGES=local`
builds the selected adapter's runtime images from this checkout when builds are enabled.
Private product source builds are not
required by the default published-image flow.

Cold source builds use a separate 1800-second timeout. Set `DEMO_BUILD_TIMEOUT`
in the owner environment when a constrained machine needs longer. A timeout
terminates the command's process group, preserves installation state and receipts,
and allows the next attempt to reuse completed image layers.

## Complete stack with identities you supply

```sh
# Set mas.mode to existing in the YAML first.
ioc-proxy-cli up -f demos/docker-compose/example-mas/ioc.yaml
cp demos/docker-compose/example-mas/identities.yaml.sample demos/docker-compose/example-mas/identities.test.yaml
chmod 600 demos/docker-compose/example-mas/identities.test.yaml
# Onboard the MAS, two agents and an MCP server in the CFN UI. Fill every returned ID.
DEMO_IDENTITY_FILE="$(pwd)/demos/docker-compose/example-mas/identities.test.yaml" ioc-proxy-cli app attach -f demos/docker-compose/example-mas/ioc.yaml
```

Without existing identities, `up` with `mas.mode: existing` starts the platform and stops
before application enrollment. `attach` validates your complete canonical YAML,
prepares and associates the actual CE using those exact IDs, and enrolls the MAS.
External CE artifacts stay under `.local/external`; they never overwrite automatic
onboarding receipts or your input YAML. `identities.test.yaml` and `.env` are ignored.
The CE receives a read-only mount of the public `mas-id` file; it does not mount
the private identity directory or require broader directory permissions.
The workspace is always `default`.

With managed CF and Envoy, use Compose service DNS for the gateway's CFN and
telemetry connections. The example defaults to `CF_ENFORCEMENT_ADDRESS=ioc-scale-cfn-svc:9003`
and `OTLP_HTTP_ENDPOINT=http://otel-collector:4318`. Managed setup also translates the
previous `host.docker.internal` defaults on ports 9003 and 4318.
When selecting OpenShell, the launcher translates this managed collector endpoint
to `host.openshell.internal:4318`: native sandboxes use the collector's published
port because they do not share Compose service DNS. The owner setting stays intact
for subsequent adapter switches.
The local verifier continues reading the committed audit over `CFN_AUDIT_HTTP_URL`
and sends requests to `127.0.0.1:18100/ask` through the dedicated ingress peer.

For a separately managed platform, set `EXAMPLE_PLATFORM=external` and supply a
complete identity file plus actual CFN/OTLP endpoints in `.env`. In that explicit
mode the launcher manages only the application/adapters; platform and CE onboarding
remain external. The default `managed` mode above starts the whole stack.

## Use the two adapters

```sh
ioc-proxy-cli app verify -f demos/docker-compose/example-mas/ioc.yaml
# Set proxy.adapter to openshell in the YAML.
ioc-proxy-cli up -f demos/docker-compose/example-mas/ioc.yaml
curl --fail-with-body http://127.0.0.1:18100/ask \
  -H 'Content-Type: application/json' -d '{"question":"Normalize   these   words."}'
# Set proxy.adapter to envoy in the YAML.
ioc-proxy-cli up -f demos/docker-compose/example-mas/ioc.yaml
```

Retain the same owner `.env` and canonical identity file. Switching retires the
previous generation and qualifies the new one; it is not zero downtime.

Envoy discovers the application HTTP connections and creates routes/clusters.
OpenShell creates three real native sandboxes and automatically
prepares scoped gateway trust. The gateway belongs to the same Compose project
`ioc-scale-demo-example-mas`, with container name
`ioc-example-mas-openshell-gateway`; it does not create a separate
installation stack. Its pinned NVIDIA v0.1.6 gateway uses development
ports `18840/18841/15092`; native sandbox UUIDs remain distinct from canonical CFN
identities. The launcher selects native NVIDIA image manifests for the Docker
engine architecture; emulated supervisors cannot supply the required Landlock
syscalls. The Docker Linux kernel must support Landlock ABI 3 or newer, and the
application image's OCI working directory must be writable by its nonroot user.
See NVIDIA's [v0.1.6 support matrix](https://docs.nvidia.com/openshell/v0.1.6/about/support-matrix).
No NOA image, SDK instrumentation substitute or local decision engine is used in
any mode.

These profiles cover declared sender paths. They do not establish universal
non-bypassability, mediation of arbitrary protocols, or production transport security.
The HTTP entry point is outside this example's mediated outbound edges.

## What verification proves

For both adapters, `verify` sends one ALLOW and one BLOCK request, checks independent
worker/MCP execution counters, and independently reads exact MAS/trace/edge decisions
from CFN's committed audit API. A transport failure, an old record, bare HTTP403 or
a restarted counter cannot pass. Ignored evidence is written under
`integration-results/example-mas-*`.

For a managed Envoy installation on an isolated Docker engine, the optional
`EXAMPLE_VERIFY_CF_FAILURE=true` campaign adds CF unavailability and a fresh recovery
request. Set `EXAMPLE_VERIFY_ENGINE_ID` to that engine's exact `docker info --format
'{{.ID}}'` result in the protected owner environment. `verify` checks engine identity,
project/service labels and the running CFN instance before stopping it. It restores
the same container in a `finally` block and waits for healthy status before audit readback.
External platforms and OpenShell are rejected by this optional campaign.

The outage must leave worker/MCP counters unchanged and produce a classified fail-closed
CF-failure audit, not a policy denial or an inactive-runtime refusal. Recovery uses a new
trace and must execute each destination exactly once. Audit readback occurs after CFN
returns; the campaign does not promise durable delivery during arbitrary outages. It
records the engine/container/image IDs, restoration status and failed attempts alongside
the normal per-case evidence. Never enable this campaign on a shared CF installation.

OpenShell verification additionally checks actual native sandbox bindings,
isolation and current leases, and requires persisted middleware authorizations
plus linked response observations for both allowed edges. The full flow was
qualified against real CFN/OXP; see [dated validation](validation.md).
The separate native enforcement smoke check remains available:

```sh
ioc-proxy-cli app smoke -f demos/docker-compose/example-mas/ioc.yaml
```

The smoke checks native sandbox/identity bindings, isolation and leases, real CF
dispositions, HTTP results and destination counters. Its evidence explicitly
records `audit_qualified=false`: use `verify` for committed CFN audit readback.
The smoke requires `LOG_FORMAT=json`.
There is no local persistence fallback. SDK telemetry and enforcement audit delivery
are separate.

```sh
ioc-proxy-cli app runtime-test -f demos/docker-compose/example-mas/ioc.yaml
/absolute/path/to/venv/bin/python -m unittest discover \
  -s tests/demos -p 'test_example_mas_*.py'
```

Application tests exercise real HTTP/MCP, genuine Observe events, sessions and
OTLP export. Setup/provisioning tests use doubles only within the test suite.
Passing them does not qualify live CFN or native adapters. Live results must name
the adapter, image references and evidence from the actual run.

## Update and stop

Atomically replace your external identity YAML when registered IDs change. The
controller watches that file and requalifies workloads. Automatic bootstrap outputs
remain bound to their provisioning receipt; editing them suspends the installation
instead of adopting new IDs. Use a separate external YAML for developer-managed
identity changes. If CE IDs/policy inputs also
changed, rerun `attach` to prepare and associate the corresponding CE. The proxy
never watches CFN registry deletions or joins identities by names/URLs.

```sh
ioc-proxy-cli down -f demos/docker-compose/example-mas/ioc.yaml
```

`down` retires the example application/adapters and its owned OpenShell gateway.
It retains the CF/SCOPE services, databases and volumes, as NOA does. It never prunes
unrelated Docker objects or deletes CFN records.

For your real MAS, replace the toy business functions and application connection
facts while retaining the identity and public runtime contracts. See
[observation.py](../../applications/example-mas/example_mas/observation.py) for SDK initialization/context,
[app.py](../../applications/example-mas/example_mas/app.py) for the flow, and
[compose](compose/) for the three native deployments. Keep secrets in protected
owner inputs, never committed samples or generated adapter configuration.

The small application HTTP endpoints carry an A2A message envelope; this example
does not implement a complete A2A AgentCard/server or replace the upstream A2A SDK.
Only the HTTP transport is supported; retired transport selections fail explicitly.

See [Docker validation](validation.md) for the dated local evidence and limitations.

### CF/SCOPE deployment migration

The managed stack uses the SCOPE CF integration API, event exporter and normalization
worker. Follow the [image selectors and migration notes](../../../docs/dependencies.md#scope-cognition-fabric-integration)
when upgrading an existing installation. Docker demos require CF #139; retain
existing persistent data and CE callback rules.
