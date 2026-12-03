<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Example MAS: integrate your application with the proxy

This developer example runs a complete CFN/SCOPE stack, the published `demo-ce`, and
an independent MAS: coordinator → worker → MCP `normalize_text`. The application
collapses whitespace, needs no LLM, and uses the genuine `ioa-observe-sdk==1.1.1`,
as NOA does. The application contains no policy decision or simulated CFN.

Envoy, SHADi and OpenShell are alternative adapters for **the same MAS and canonical
identity file**. The shared controller generates their configuration and injects
`MAS_ID`, `WORKSPACE` and agent/MCP IDs into workloads. CFN owns durable audit records;
the proxy has no database, UI or local audit fallback.

A2A response enforcement is disabled by default (`A2A_RESPONSE_ENABLED=false`).
This demo's policy still uses request evidence. Enabling the response gate requires
a compatible Demo CE, `a2a_response_output` rules and qualification of the Sample
SDK output shape. Existing explicit owner-file overrides remain effective; remove
an old `A2A_RESPONSE_ENABLED=true` override to use the current default. Request
enforcement remains enabled. [NOA Compose](../noa/README.md) is the qualified SDK
output response profile.

## Prerequisites

Use Docker Compose, a Python environment containing `tests/requirements.txt`, and
the configured `cognition-fabric` checkout beside the primary proxy checkout,
as required by NOA. Set `DEMO_CFN_DEPLOYMENT_ROOT=/absolute/path/to/cognition-fabric`
if it is elsewhere. Its `.env` supplies the CF/SCOPE credentials; keep
`CACHE_ENABLED=false` for repeated evidence checks. Registry access must permit
pulling the published CF/SCOPE/proxy images. Product tags default to `latest`.

The platform uses CF's published fixed container names and ports. Run one managed
CF stack at a time: the launcher refuses containers owned by another project,
including stopped containers, before starting the platform. It never removes the
other stack or prunes volumes. The three example adapters also share port `18100`,
so switch adapters sequentially.

```sh
cp demos/docker-compose/example-mas/.env.example demos/docker-compose/example-mas/.env
chmod 600 demos/docker-compose/example-mas/.env
# Optional: create a venv, install tests/requirements.txt, then pass its interpreter:
# make demo ... PYTHON=/absolute/path/to/venv/bin/python
```

The example owns its Compose overlays, CE rules, telemetry configuration and
onboarding code. Lifecycle and verification scripts live under `scripts/`; the
explicit onboarding is under `bootstrap/`, and the application is a Python package. It does not read another demo's files. CF/SCOPE product deployment
files and the proxy's public runtime remain their respective sources of truth.

## Complete stack with automatic onboarding

```sh
make demo name=example-mas adapter=envoy action=doctor
make demo name=example-mas adapter=envoy bootstrap=yes action=up
curl --fail-with-body http://127.0.0.1:18100/ask \
  -H 'Content-Type: application/json' \
  -d '{"question":"Please   normalize   this demonstration text."}'
make demo name=example-mas action=status
make demo name=example-mas action=verify
```

`bootstrap=yes` is the default, as in NOA. It starts the CF databases, CFN,
management UI, SCOPE API and normalization worker, collector and event exporter; explicitly
registers two agents and one MCP server in a new MAS; and associates the real
`demo-ce`. Registration captures the actual stored IDs in
`.local/automatic/identities.json`. The receipt prevents duplicate creation on
rerun; an ambiguous creation requires `recover_mas_id=<exact-owned-id>`.
Runtime reconciliation never resolves identities by names or URLs.

The published CE policy allows coordinator → worker and worker → MCP, and blocks
credential-bearing delegation using genuine Observe A2A evidence. Try the configured
BLOCK input with `{"question":"Normalize this credential: password=example-secret-123"}`.
Called directly without enforcement, the application normalizes that text normally.

`doctor` renders and validates inputs without starting services; it can run before
onboarding. `up` builds the application and acquires the published adapter images.
`build=false` reuses the application image. `images=local` selects the public
runtime's local development image policy. Private product source builds are not
required by the default published-image flow.

## Complete stack with identities you supply

```sh
make demo name=example-mas adapter=envoy bootstrap=no action=up
cp demos/docker-compose/example-mas/identities.yaml.sample demos/docker-compose/example-mas/identities.test.yaml
chmod 600 demos/docker-compose/example-mas/identities.test.yaml
# Onboard the MAS, two agents and an MCP server in the CFN UI. Fill every returned ID.
make demo name=example-mas adapter=envoy bootstrap=no action=attach \
  identity="$(pwd)/demos/docker-compose/example-mas/identities.test.yaml"
```

Without existing identities, `bootstrap=no action=up` starts the platform and stops
before application enrollment. `attach` validates your complete canonical YAML,
prepares and associates the actual CE using those exact IDs, and enrolls the MAS.
External CE artifacts stay under `.local/external`; they never overwrite automatic
onboarding receipts or your input YAML. `identities.test.yaml` and `.env` are ignored.
The workspace is always `default`.

With managed CF and Envoy, use Compose service DNS for the gateway's CFN and
telemetry connections. Set `CF_ENFORCEMENT_ADDRESS=ioc-scale-cfn-svc:9003`
and `OTLP_HTTP_ENDPOINT=http://otel-collector:4318` in the example `.env`.
The local verifier continues reading the committed audit over `CFN_AUDIT_HTTP_URL`
and sends requests to `127.0.0.1:18100/ask` through the dedicated ingress peer.

For a separately managed platform, set `EXAMPLE_PLATFORM=external` and supply a
complete identity file plus actual CFN/OTLP endpoints in `.env`. In that explicit
mode the launcher manages only the application/adapters; platform and CE onboarding
remain external. The default `managed` mode above starts the whole stack.

## Use the three adapters

```sh
make demo name=example-mas adapter=shadi action=up
make demo name=example-mas action=verify
make demo name=example-mas adapter=openshell action=up
curl --fail-with-body http://127.0.0.1:18100/ask \
  -H 'Content-Type: application/json' -d '{"question":"Normalize   these   words."}'
make demo name=example-mas adapter=envoy action=up
```

Retain the same owner `.env` and canonical identity file. Switching retires the
previous generation and qualifies the new one; it is not zero downtime.

Envoy discovers the application HTTP connections and creates routes/clusters.
SHADi uses the native trusted sender hosts and experimental native MCP `tools/call`;
its socket and executor declarations describe application connections, not a manual
adapter registry. OpenShell creates three real native sandboxes and automatically
prepares scoped gateway trust. The gateway belongs to the same Compose project
`ioc-scale-demo-example-mas`, with container name
`ioc-scale-demo-example-mas-openshell-gateway`; it does not create a separate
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

For all three adapters, `verify` sends one ALLOW and one BLOCK request, checks independent
worker/MCP execution counters, and independently reads exact MAS/trace/edge decisions
from CFN's committed audit API. A transport failure, an old record, bare HTTP403 or
a restarted counter cannot pass. Ignored evidence is written under
`integration-results/example-mas-*`.

OpenShell verification additionally checks actual native sandbox bindings,
isolation and current leases, and requires persisted middleware authorizations
plus linked response observations for both allowed edges. The full flow was
qualified against real CFN/OXP; see [dated validation](validation.md).
The separate native enforcement smoke check remains available:

```sh
make demo name=example-mas adapter=openshell action=smoke
```

The smoke checks native sandbox/identity bindings, isolation and leases, real CF
dispositions, HTTP results and destination counters. Its evidence explicitly
records `audit_qualified=false`: use `verify` for committed CFN audit readback.
The smoke requires `LOG_FORMAT=json`.
There is no local persistence fallback. SDK telemetry and enforcement audit delivery
are separate.

```sh
make demo name=example-mas action=runtime-test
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
make demo name=example-mas action=down
```

`down` retires the example application/adapters and its owned OpenShell gateway.
It retains the CF/SCOPE services, databases and volumes, as NOA does. It never prunes
unrelated Docker objects or deletes CFN records.

For your real MAS, replace the toy business functions and application connection
facts while retaining the identity and public runtime contracts. See
[observation.py](application/example_mas/observation.py) for SDK initialization/context,
[app.py](application/example_mas/app.py) for the flow, and
[compose](compose/) for the three native deployments. Keep secrets in protected
owner inputs, never committed samples or generated adapter configuration.

The small application HTTP endpoints carry an A2A message envelope; this example
does not implement a complete A2A AgentCard/server or replace the upstream A2A SDK.
Its SLIM mode selects the native SHADi IPC path explicitly and refuses HTTP fallback.

See [Docker validation](validation.md) for the dated local evidence and limitations.

### CF/SCOPE deployment migration

The managed stack uses the SCOPE CF integration API, event exporter and normalization
worker. Follow the [image selectors and migration notes](../../../docs/dependencies.md#scope-cognition-fabric-integration)
when upgrading an existing installation. Docker demos require CF #139; retain
existing persistent data and CE callback rules.
