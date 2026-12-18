<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC Enforcement Proxy CLI

Configure a multi-agent system (MAS) with the IoC Enforcement Proxy.
Choose Envoy or OpenShell on Docker Compose or Kubernetes, connect an
existing CF/SCOPE platform or deploy a managed stack, and optionally manage a
Cognition Engine (CE).

The command and Python distribution are named `ioc-proxy-cli`. The Python import
is `ioc_proxy_cli`.

The package includes a CLI, Python API and versioned deployment resources.
Supply your application's Compose file or existing Kubernetes workloads,
the adapter prerequisites and either canonical IDs or registration inputs.
With published images, the installation uses bundled CF deployment assets.
Compose can also build application sources when `runtime.build: true`.

For a native Compose application, start with [one v2 YAML](#one-onboarding-file-for-compose-and-envoy).
For several agents sharing a Python process, use the [Python quickstart](#quickstart-for-an-existing-python-application).

## Install and start

Install [ioc-proxy-cli from PyPI](https://pypi.org/project/ioc-proxy-cli/)
with Python 3.10 or newer on Linux or macOS.

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install ioc-proxy-cli
```

If you have a v2 `ioc.yaml`, skip `init`. For the [standalone demos](#start-a-demo-with-the-cli),
install the CLI from the same checkout as the examples with
`python3 -m pip install ./cli` from the repository root. Prepare the application
settings, then run `ioc-proxy-cli up -f ioc.yaml` in its directory.
Use `ioc-proxy-cli init` for the separate v1 `setup.yaml` workflow.

To update an existing installation, activate its virtual environment and run

```sh
python3 -m pip install --upgrade ioc-proxy-cli
ioc-proxy-cli --version
```

### Create a v1 installation

If you prefer the interactive installer, run `ioc-proxy-cli init` in your
application directory after installation. To use the repository's dedicated
development environment, run these commands from the monorepo root.

```sh
make cli-install
. cli/.venv/bin/activate
ioc-proxy-cli init
```

The v1 `init` assistant asks for the installation name, adapter,
infrastructure, existing cluster or Minikube, managed or external CF/SCOPE,
existing MAS identities or registration, and optional CE. It writes configuration
and starter input files without acquiring images or starting services.

After filling in the generated inputs, inspect the plan and apply it.

```sh
ioc-proxy-cli --config setup.yaml doctor
ioc-proxy-cli --config setup.yaml compatibility
ioc-proxy-cli --config setup.yaml plan
ioc-proxy-cli --config setup.yaml up
```

Install Docker with Compose for Compose deployments; Kubernetes deployments need
kubectl and Helm, plus Minikube when selected. Image registry access, network
connectivity, cluster permissions, secrets and qualified adapter images must be
available in your environment. Package installation and offline checks do not
establish live compatibility or enforcement.

## Quickstart for an existing Python application

Use one onboarding file for Plain Python, LangChain and LangGraph. Start with
the two-agent example below, or map the same keys to your instrumented
functions. You can skip `init` for this path.

### Prerequisites

- A running Cognition Fabric (CF) with a configured CF node (CFN), a Cognition
  Engine (CE) and a policy for your agents and model. Use a test account.
- Read access to the MAS for lookup by name, or your MAS ID, two agent IDs
  and the registered provider ID for the explicit example below.
- A reachable OpenAI-compatible chat completions endpoint. The examples
  make two billable requests per run if you use a paid model.
- Python 3.10+, Docker with Linux containers and this checkout. Use the CLI
  and sidecar installer from the same revision. No additional Python image
  is required for the host application.

### Install once

From the repository root, activate your application environment and run

```sh
python3 -m pip install './cli[gateway]' opentelemetry-sdk
make python-runtime-images
```

The build prepares the standard Envoy Contrib, sidecar and traceparent Wasm
images locally. The sidecar installer supplies the existing `ioc-proxy-entrypoint`
and Go filter. The CLI starts that entrypoint in cooperative mode.
For a prebuilt installation, use `runtime.image` for Envoy,
`runtime.sidecar_image` and `runtime.wasm_image` for the two installers.
Set `proxy.images` to `pull` only with accessible, compatible image references.
Run `ioc-proxy-cli images -f ioc.yaml` to inspect the selected images.

### Set environment variables

| Variable | Required for | Value |
| --- | --- | --- |
| `IOC_CF_ENFORCEMENT_ADDRESS` | Gateway | CFN enforcement host and port, such as `cf.example.org:9003` |
| `MODEL_URL` | Model example | Provider base URL ending in `/v1`, reachable from Envoy |
| `MODEL_NAME`, `OPENAI_API_KEY` | Example application | Model name and a test credential supplied by your application environment |
| `TOOLS_URL` | Only with the optional MCP entry | HTTP endpoint including the MCP path |
| `IOC_CF_MANAGEMENT_URL`, `IOC_PROXY_CLI_TOKEN` | Lookup and registration | Management endpoint and token if required |

Keep credentials out of YAML and URLs. Use `host.docker.internal` for services
on the Docker Desktop host. CF transport uses TLS by default. For an isolated
plaintext development CFN, add `proxy: {environment: {CF_ENFORCEMENT_ALLOW_PLAINTEXT: "true"}}`.

### Use just the agent names

For an existing instrumented Python process, save this as `ioc.yaml`. Use
the registered MAS name and the complete set of agent names.

```yaml
version: 2
name: radar
runtime: {type: python}
agents: [supervisor, researcher, analyst]
```

Set `IOC_CF_ENFORCEMENT_ADDRESS`, `IOC_CF_MANAGEMENT_URL`, `IOC_CFN_NAME`
and, when authentication is enabled, `IOC_PROXY_CLI_TOKEN`. The default
workspace must already be bound to that online CFN. Set one of
`OPENAI_BASE_URL` or `AI_GATEWAY_BASE_URL` for the provider named `model`,
`MCP_SERVER_URL` for the HTTP MCP server named `tools`, or both a provider
and a server. At least one destination is required. Keep API keys in the
application. Use the explicit destination lists for other names or to
ignore ambient endpoint variables. Providing either list disables inference
for both.

```sh
ioc-proxy-cli plan -f ioc.yaml
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli doctor --live -f ioc.yaml
```

Pass the returned `IOC_PYTHON_CLIENTS` path to the instrumented application.
Add `runtime.command` to use `ioc-proxy-cli run`. Use
`ioc-proxy-cli down -f ioc.yaml` to remove the gateway. Keep the private
installation directory to preserve identity bindings.

Planning is offline. On each `up`, the default `resolve` mode reads CF
management and requires one matching MAS and exact membership. It recognizes
the CLI's registration UUID suffix and checks the MCP transport and URL.
Missing or ambiguous names and changed IDs stop startup. Use this shortcut
only in a workspace whose administrators you trust. For production deployments
with preapproved IDs use the explicit mapping below. Only an explicit
`mas: {mode: register}` requests creation. Neither mode installs a model,
adds instrumentation or changes CE policy.

### Create ioc.yaml

Copy [python.yaml](examples/python.yaml) to your application directory as
`ioc.yaml` and [plain_agents.py](examples/plain_agents.py) alongside it.
Replace all four `REPLACE_...` values with the exact registered IDs. The
example maps the logical keys `researcher` and `supervisor` to one process.
Choose keys that stay distinct when lowercased within each workload. For
example, `Analyst` and `analyst` could share a certificate directory on macOS.

### Start enforcement

Run from that directory with the same Python environment active.

```sh
ioc-proxy-cli up -f ioc.yaml
```

For **automatic registration**, replace the MAS block with `mas: {mode: register}`,
remove the IDs from the agents and provider and add `fabric: {cfn_name: my-cfn}`.
Set the management variables above. The default workspace must already be bound
to that CFN. Confirm that the CE covers the new IDs before sending traffic.
Keep the private `.ioc-proxy-cli` directory for repeat runs and removal.

### Verify your integration

```sh
ioc-proxy-cli doctor --live -f ioc.yaml
ioc-proxy-cli run -f ioc.yaml
```

Expect `ready: true` and two distinct agent IDs. The example prints a trace ID
and the answer. Find that trace in CF audit. Expect the researcher and then
the supervisor to call the model, each with its own span and matching CFN
and proxy records. Repeat with a test policy denying the researcher.
Expect HTTP 403, a blocked record and no model request for that span.
The supervisor should not run after that denial.

See [Python examples](#python-examples) for other frameworks and deployments.
Run `ioc-proxy-cli down -f ioc.yaml` before changing the command, updating
the gateway or removing local client keys. Repeat `up` after editing.

### What the application must do

Keep your existing OpenTelemetry provider. The standalone example starts its
own provider only to create local spans. Bind each trusted invocation with
`@as_agent`, provide an activity span per request and route the supported
clients through the gateway. Use `@internal_agent` and `runtime.internal_port`
for selected local calls. The CLI manages identity mapping, gateway
configuration, client certificates and lifecycle. The application owns its
credentials, deployment, instrumentation and the choice of calls to mediate.

This mode supports buffered JSON chat completions and HTTP MCP `tools/call`.
Streaming, arbitrary SDK traffic and unwrapped local calls are outside its
coverage. Code within the same process can use any of its client identities
or contact a destination directly. Use separate trust domains for untrusted
code.

### Diagnose a problem

- Before startup, `doctor -f ioc.yaml` checks prerequisites and maps each
  workload to its configured keys. A null ID means registration is pending.
  Use `plan -f ioc.yaml` to preview changes without contacting CF.
- After startup, `doctor --live` runs the shared entrypoint's diagnostics
  in each owned gateway. The command needs Docker exec or Kubernetes Pod
  list and exec permissions. It checks identity mappings, local TLS listeners
  and TCP reachability to the CFN and declared destinations. A failed live
  check exits 2. It sends no application payload or provider credential.
- A successful TCP check cannot establish policy behavior, remote TLS trust
  or audit delivery. `enforcement_verified` stays false. Use the allowed and
  denied calls above to verify actual coverage.
- If the gateway is unavailable, use `status` and `logs` for local Python,
  or check the service or Pod logs for container workloads. If a Compose
  service mounts the project root, keep the onboarding YAML outside that
  mount and use a relative path to the application Compose file.

## Python examples

Start with the [Python quickstart](#quickstart-for-an-existing-python-application).
Choose one runtime per onboarding file. Run `down` with the original file
before switching examples. Use a test account, as the model may charge per call.

### Plain Python

Use [python.yaml](examples/python.yaml) as `ioc.yaml` alongside
[plain_agents.py](examples/plain_agents.py). Keep `[python3, plain_agents.py]`
as the command. The researcher asks the question and the supervisor summarizes
the answer in the same trace.

### LangChain

Keep both files from the plain example, add
[langchain_agents.py](examples/langchain_agents.py) and install `langchain-core`.
Set `runtime.command` to `[python3, langchain_agents.py]`. Each runnable
uses the identity of its decorated function.

### LangGraph

Keep both files from the plain example, add
[langgraph_agents.py](examples/langgraph_agents.py) and install `langgraph`.
Set `runtime.command` to `[python3, langgraph_agents.py]`. The graph invokes
the same researcher and supervisor. Deny the researcher in your test policy
and check that the supervisor never reaches the model.

### Multiple agents in one process

Pair [app.py](examples/app.py) with [radar-python.yaml](examples/radar-python.yaml).
Replace the sample IDs and remove the unused `mcp_servers` block for this example.
Follow the [mixed framework setup](#one-process-with-plain-python-langchain-and-langgraph)
to configure tracing and the SDK clients. A LangGraph node calls a LangChain
runnable that invokes a plain Python function. Expect three model calls in
order from the analyst, researcher and supervisor.

### Docker Compose

Point [radar-compose.yaml](examples/radar-compose.yaml) at your Compose file
and service in a dedicated project. Start with one replica and no existing
containers for the selected services. The CLI adds an override and starts
the application with its own command. See [container requirements](#containerized-python-workloads)
before running `up`. Running `down` removes the selected containers.

### Kubernetes

Set the context, namespace, Deployment, container and non-root UID in
[radar-kubernetes.yaml](examples/radar-kubernetes.yaml). Follow the
[operator and image prerequisites](#containerized-python-workloads).
Preview with `ioc-proxy-cli plan -f radar-kubernetes.yaml`. Applying the
patch with `up` triggers a rollout. Check the rollout and test the running
application. Both container runtimes supply `IOC_PYTHON_CLIENTS` automatically.

## Advanced Python onboarding

### Existing identities

Use `mas.mode: existing` and copy the exact CF IDs for the MAS, agents and
destinations. Keep logical keys unique within a workload even after lowercasing.
Inspect mappings with `ioc-proxy-cli doctor -f ioc.yaml`.

### Automatic registration

Set `mas: {mode: register}` and `fabric: {cfn_name: my-cfn}`. Remove the
sample IDs and supply the management variables from the
[environment table](#set-environment-variables). Bind the default workspace
to that CFN first. Keep the private `.ioc-proxy-cli` directory across runs.
Verify policy coverage for the registered IDs before using the application.

### Custom middleware

Bind trusted entry points with `@as_agent` and keep an active span per request.
The [framework guide](#one-process-with-plain-python-langchain-and-langgraph)
shows LangChain middleware and SDK client configuration. To check a local
handoff before executing it, configure `runtime.internal_port` and
[decorate the callee](#authorize-selected-internal-python-calls) with `@internal_agent`.

### Providers and MCP servers

Declare the provider URL through `MODEL_URL` and keep its credentials in the
application. For HTTP MCP `tools/call`, set `TOOLS_URL` to the full endpoint,
declare its registered destination and use `post_json("MCP_SERVER_URL", payload)`
inside the handler. Remove unused destinations. See
[local gateway setup](#local-python-with-a-docker-gateway) for the client contract.

### Security model

Agents in a process share trust and can access each other's credentials.
The gateway rejects streaming. Direct traffic and unwrapped internal calls
fall outside this cooperative coverage. Separate workloads that need isolation and enforce egress independently.
For native OpenShell, see [OpenShell with one YAML](#openshell-with-one-yaml).

### Troubleshooting

Use [diagnostics](#diagnose-a-problem) to check identities and connectivity.
If readiness passes, compare an allowed and a denied test trace with CF audit.
For a missing decision, check the active span, agent key and gateway client.
For a denied call, confirm the upstream received no request for that span.

## OpenShell with one YAML

Use this experimental native adapter with external CF or the managed Compose stack described below.
Choose one runtime and one identity per native workload. The controller maps
sandbox UUIDs to registered IDs. For several logical agents inside one process,
use the [cooperative Python quickstart](#quickstart-for-an-existing-python-application).
Existing v1 installations can keep their current files.

### Choose the runtime

Install this revision from the repository root with
`python3 -m pip install ./cli` in a Python 3.10+ environment. Copy the
appropriate example to your application directory as `ioc.yaml`. For external CF set
`IOC_CF_ENFORCEMENT_ADDRESS` to the CFN host and port reachable from the
middleware. Keep your normal application deployment and instrumentation.

**Docker Compose** — Use [openshell-compose.yaml](examples/openshell-compose.yaml).
Set the exact project name in `runtime.project` if it differs from `name`.
Use the service names from your Compose file. The native controller replaces
selected application containers with sandboxes. Start with a disposable
project that meets the [native Docker requirements](#docker-compose-proxy).
Provide an authenticated OpenShell gateway on the same Docker daemon with
the middleware already registered. Export these settings before invoking the CLI.

| Variable | Value |
| --- | --- |
| `OPENSHELL_GATEWAY` | Registered gateway name |
| `OPENSHELL_GATEWAY_ENDPOINT` | HTTPS origin reachable from the controller |
| `OPENSHELL_GATEWAY_ID` | Gateway ID used to verify the signed request |
| `OPENSHELL_CLI_CONFIG_DIRECTORY` | Absolute path to the protected CLI configuration root |
| `OPENSHELL_GATEWAY_PUBLIC_KEY_FILE` | Absolute path to the gateway signing public key |
| `OPENSHELL_MIDDLEWARE_TLS_DIRECTORY` | Protected directory containing `tls.crt`, `tls.key` and `ca.crt` |

Use the gateway's registered port, audience and middleware name. Override
`OPENSHELL_MIDDLEWARE_PORT`, `OPENSHELL_MIDDLEWARE_AUDIENCE` and
`OPENSHELL_MIDDLEWARE_NAME` in `proxy.environment` if they differ from
`15091`, `urn:ioc:openshell:mediation` and `ioc-mediation`. For prebuilt
local images use `proxy.images: local` and set `OPERATOR_DOCKER_IMAGE` and
`OPENSHELL_MIDDLEWARE_IMAGE` there.

**Kubernetes** — Use [openshell-kubernetes.yaml](examples/openshell-kubernetes.yaml).
Set `runtime.context` and `runtime.namespace` for your existing Deployments.
Optionally set `runtime.release`, `runtime.operator_namespace` and
`runtime.manifests` (a list of rendered application files for compatibility
checks). The CLI generates private Helm values. Supply both
`OPENSHELL_CLIENT_IMAGE` and `OPENSHELL_MIDDLEWARE_IMAGE` as full image
references pinned by `@sha256:` digest. Verify Strict supplemental groups,
Agent Sandbox and NetworkPolicy enforcement using the
[native operator prerequisites](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/operator.md#experimental-native-openshell).
Only then set `proxy.openshell.cni_qualified` and
`proxy.openshell.agent_sandbox_installed` to the boolean `true`. These
acknowledgements do not install or qualify the prerequisites. For CF mTLS,
set `OPENSHELL_CF_TLS_SECRET` in `proxy.environment` to the name of a Secret
in the workload namespace containing `ca.crt`, `tls.crt` and `tls.key`.

### Select identities and start

Specify one `service` or `deployment` per agent or MCP server. Use one
replica per MCP server and remove unused entries.

- **Existing identities on external CF.** Replace the example IDs with
  the exact CF IDs. A model destination uses `providers` with `setting`
  and `id`.
- **New registration on external CF.** Use `mas: {mode: register}`, select
  `fabric.cfn_name` or `fabric.cfn_id`, and replace each member ID with a
  unique `name`. Set `IOC_CF_MANAGEMENT_URL` and the token if required.
  Confirm that the CE policy covers the new IDs.
- **Managed Compose.** Use the [OpenShell example](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/example-mas/ioc.openshell.yaml)
  with the [local platform settings](#one-onboarding-file-for-compose-and-envoy).
  Keep `mas.mode: register` and omit `fabric`. The CLI creates the CFN and
  binds the workspace. Supply the gateway and trust settings described above.

For either registration path, provide each MCP server's native `config`
and `transport: streamable-http`. Save the selected example as `ioc.yaml`
or pass its actual filename to every command.

OpenShell environment entries accept a literal or a complete reference to
the same variable, such as `${OPENSHELL_CLIENT_IMAGE}`. Keep private key
contents out of YAML. Express deadlines as strings in seconds or milliseconds.
Keep `CF_ENFORCEMENT_TIMEOUT` (default `2s`) below the middleware timeout
(`4s` by default on Docker, fixed at `3s` on Kubernetes). OpenShell fails closed.

```sh
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
ioc-proxy-cli compatibility -f ioc.yaml
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
```

### Verify and retire OpenShell

Check for an active binding. Send an allowed and a denied instrumented
request. Match the source, destination, trace and span in CF audit. Check
the receiving application counted only the allowed request. Repeat `up`
and verify that the same sandbox IDs remain. Keep the private
`.ioc-proxy-cli` directory and the original adapter and gateway ID for
retirement. Run `ioc-proxy-cli down -f ioc.yaml` and confirm the native
sandboxes have gone. Registration records and recovery state persist.
For managed Compose, follow with `ioc-proxy-cli platform-stop -f ioc.yaml`.
See [live verification](https://github.com/ioc-project/enforcement-proxy/blob/main/scripts/integration/openshell/README.md).

## Configure your MAS

### One onboarding file for Compose and Envoy

Install the CLI from this revision and skip `init`. Bring your instrumented
services, Docker Compose, registry access and the application's Compose file.
Use one service per agent or MCP server for native activation. For several
agents in one process see the Python workload examples below.

**Local development on Docker Desktop.** A native Compose application can
start CF, CFN, SCOPE and the Template CE with Envoy or OpenShell. For OpenShell
prepare the authenticated gateway and trust material first. Save this example
beside a Compose file containing a `planner` service with an MCP connection to
`tools`. For runnable applications see the [standalone demos](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md).

```yaml
version: 2
name: travel
runtime: {type: docker-compose, file: compose.yaml}
platform: {mode: managed}
ce: {mode: managed, type: template, decision: allow}
mas: {mode: register}
agents: [{name: Planner, service: planner}]
mcp_servers:
  - name: Tools
    service: tools
    transport: streamable-http
    config: {url: "http://tools:8000/mcp"}
```

Run `ioc-proxy-cli up -f ioc.yaml`. Omit `fabric` in managed mode. The CLI
generates private credentials, waits for the local platform, binds the default
workspace to `travel-cfn`, registers the MAS, starts and associates the CE
and activates the proxy. Set `platform.timeout` in seconds (default 900).
The local CFN uses plaintext on `host.docker.internal:9003`. Point application
telemetry at `http://host.docker.internal:4318`. The Template CE allows all
calls by default. Set `decision: deny` for a block test. Use only on an
isolated development host. Run one managed platform at a time.

Run `ioc-proxy-cli down` to retire enforcement and stop the managed CE,
then `ioc-proxy-cli platform-stop` to stop CF and SCOPE. Reuse the same
directory, name and Docker engine for `up`. Keep the generated
`.ioc-proxy-cli/travel/platform.env`, installation receipt and volumes together.
Switching modes requires a separate installation.

**External CF.** Omit `platform` or set `platform: {mode: external}`. Supply a
running CF/SCOPE and a configured CFN. The CLI leaves those services running.
Copy [ioc.yaml](examples/ioc.yaml) beside your Compose file. Replace the example
IDs with registered IDs and service names with exact Compose keys. Set
`runtime.project` if the Compose project differs from the installation name.
The CFN address must be reachable from the proxy containers.

```sh
export IOC_CF_ENFORCEMENT_ADDRESS=cfn.example.com:9003
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
```

`-f` aliases `--config`. Paths resolve relative to the onboarding YAML.
`doctor` and `plan` inspect inputs without writing installation state.
`up` checks Compose compatibility before enrollment and prepares private runtime
files under `.ioc-proxy-cli/<name>/`. Keep this directory private and out of
version control. Preserve it for retries and `ioc-proxy-cli down -f ioc.yaml`.
Verify enforcement using real allowed and denied interactions separately.

For an existing provider add `providers: [{setting: OPENAI_BASE_URL, id: MODEL_ID}]`.
To register a new MAS instead, set `IOC_CF_MANAGEMENT_URL` to the management
HTTP(S) endpoint and supply `IOC_PROXY_CLI_TOKEN` through the environment if
required. The default workspace must already be bound to the selected CFN.
Use this complete alternative after adjusting the names, service keys and URL.

```yaml
version: 2
name: travel
runtime: {type: docker-compose, file: compose.yaml}
fabric: {cfn_name: travel-cfn}
mas: {mode: register}
agents:
  - {name: Planner, service: planner}
mcp_servers:
  - name: Tools
    service: tools
    transport: streamable-http
    config: {url: "http://tools:8000/mcp"}
providers:
  - {name: Model, setting: OPENAI_BASE_URL}
```

For external registration, select exactly one of `fabric.cfn_name` and `fabric.cfn_id`.
Each registration key defaults to the member name. Set a distinct `key` if names
overlap. The CLI reuses its registration receipt on subsequent runs.
`fabric.enforcement_address` and `fabric.management_url` accept literal endpoints
or a complete environment reference such as `${MY_CFN_ADDRESS}`. Set
`fabric.token_env` to a variable name only. Keep secrets out of YAML.
`proxy.adapter` defaults to `envoy` and `proxy.images` to `pull` (or select `local`).
Optional `proxy.environment` values are literal single-line strings. Supported
keys are `CF_ENFORCEMENT_TIMEOUT`, `CF_ENFORCEMENT_ALLOW_PLAINTEXT`, `LOG_LEVEL`,
`LOG_FORMAT`, `MAX_MEDIATED_BODY_BYTES`, `AUDIT_CAPTURE_MAX_BYTES`,
`RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS`, `AUDIT_RPC_TIMEOUT` and `AUDIT_QUEUE_CAPACITY`.

### Multiple agents in one Compose service

Use [radar.yaml](examples/radar.yaml) beside your native Compose file. The
example models one service called `app` running three logical agents. It also
works alongside other services with one agent or one MCP server each. The
service selects a physical workload. The key identifies an application agent
independently of the framework or CF display name.

For existing IDs, replace the sample values with the registered MAS and agent
IDs. Run `ioc-proxy-cli plan -f radar.yaml` with the CFN address configured.
Inspect `identity.workloads` for one entry with three `agent_ids`. No CF call
or state write is required.

For registration, use the same runtime, set the management environment above
and replace the membership sections with the following.

```yaml
fabric: {cfn_name: radar-cfn}
mas: {mode: register}
agents:
  - {service: app, key: supervisor, name: Supervisor}
  - {service: app, key: researcher, name: Researcher}
  - {service: app, key: analyst, name: Analyst}
```

```sh
ioc-proxy-cli register -f radar.yaml --dry-run
ioc-proxy-cli register -f radar.yaml
```

Registration checks Docker ownership and creates the MAS in CF. Keep
`.ioc-proxy-cli/radar/identities.yaml` and the registration receipt together.
Retries reuse the exact owned IDs, including when the agent list is reordered.
Changes to registered membership require a separate installation or explicit
reconciliation. Shared keys must start with an ASCII letter or digit and contain
up to 64 ASCII letters, digits, dots, underscores or hyphens. Choose an explicit
key for each existing shared agent. In registration mode a valid name can serve
as its default key.

**The native Docker controller blocks shared-service activation.**
For instrumented Python, use the [cooperative workloads](#containerized-python-workloads) configuration instead.
The plan reports the logical keys and an empty activation step list. Doctor
and compatibility report the missing per-interaction identity. Neither `up`
nor `proxy-up` registers agents or launches a proxy in this case. Editing YAML
alone leaves previously deployed services unchanged. The application will
need a way to select and validate the caller at each interaction.

### Local Python with a Docker gateway

Use [radar-python.yaml](examples/radar-python.yaml) when one process hosts
multiple agents. Python runs on the host. Docker runs an independent Envoy
gateway and publishes its mTLS listener on IPv4 loopback only. Treat all code
in the application process as one trust domain.

**Prerequisites.** Use an instrumented Python application, external CF/SCOPE,
Docker, and this revision of the CLI in the application's Python environment.
Build the existing sidecar installer and prepare the Envoy and Wasm images
once from the repository root. The CLI installs the shared entrypoint and filters
into a private directory and mounts them read-only into Envoy.

```sh
make python-runtime-images
python3 -m pip install ./cli
```

Copy the example to the application directory and replace the IDs with the
registered MAS, agent and destination IDs. Keep only the destinations you use.
Set the following variables to addresses reachable **from the container**.
Use `host.docker.internal` for host services. CF uses TLS by default. Local
test doubles can opt into plaintext with
`proxy.environment: {CF_ENFORCEMENT_ALLOW_PLAINTEXT: "true"}`.

```sh
export IOC_CF_ENFORCEMENT_ADDRESS=cfn.example.com:9003
export MODEL_URL=https://models.example.com/v1
export TOOLS_URL=https://tools.example.com/mcp
ioc-proxy-cli doctor -f radar-python.yaml
ioc-proxy-cli plan -f radar-python.yaml
ioc-proxy-cli up -f radar-python.yaml
```

To create identities instead, use `mas: {mode: register}`, remove member IDs,
supply `fabric.cfn_id` or `fabric.cfn_name` and configure the management
environment described above. Registration uses each stable key as its default
display name. The local runtime supports two provider settings
(`OPENAI_BASE_URL` and `AI_GATEWAY_BASE_URL`) and one HTTP MCP endpoint.
The MCP hostname must use ASCII letters, digits, dots, underscores or hyphens.
Use a DNS alias for an IPv6 literal or a reserved name such as `gateway` or
`client-<agent-key>`. The CLI checks these names before registering with CF.

**Connect your application.** Scope each logical agent at entry. Inside an
instrumented activity, use the client for outbound calls. Supply the actual
activity's W3C `traceparent` explicitly if you do not have an active
OpenTelemetry span. The gateway submits the corresponding trace and span IDs
to CF and sends audit records through the sidecar.

```python
from ioc_proxy_cli.runtime import agent, post_json

def research(messages, token):
    with agent("researcher"):
        status, body = post_json(
            "OPENAI_BASE_URL",
            {"model": "example", "messages": messages},
            headers={"Authorization": f"Bearer {token}"},
        )
        if status != 200:
            raise RuntimeError(f"Model request failed with HTTP {status}")
        return body
```

`post_json` supports buffered chat completions and MCP `tools/call` JSON
requests. It preserves native MCP `params._meta.traceparent` and rejects
conflicting explicit values. For async code use `await asyncio.to_thread(post_json, ...)`
inside the scope. Each request has its own TLS connection. Missing identity,
invalid activity context or an unavailable proxy fails the call without
retrying directly against the upstream.

**Launch.** `up` starts only the gateway. Run `ioc-proxy-cli run -f radar-python.yaml`
to start the configured argv in the YAML directory. Alternatively, omit
`runtime.command`, set `IOC_PYTHON_CLIENTS` to the private manifest path shown
by `up` or `status` and start the app yourself. Treat the state directory as
private key material. Keep it out of source control. Never run untrusted
commands or gateway images.

```sh
ioc-proxy-cli status -f radar-python.yaml
ioc-proxy-cli logs -f radar-python.yaml
ioc-proxy-cli down -f radar-python.yaml
```

`Listening` confirms the local TLS connection. Verify actual decisions and audit
against your CF separately. Stop the application before `down`, which removes
the owned gateway and its local client credentials. Registration receipts
remain available. Restart with `down` then `up` after configuration changes
or before the 24-hour client certificates expire.

If Docker loses the response to local gateway creation, retry `up` or `down`
with the original configuration. For an incomplete receipt the CLI only
recovers an unstarted container after checking its engine, installation
name, label, image, command and private mounts.

This integration is cooperative. Direct network traffic and in-process calls
remain possible. A process can access every client key in its manifest.
Framework bindings and SDK transports are opt-in. Compose shared-service
activation through the native Docker controller remains blocked independently.

To repeat the opt-in Docker Desktop test, activate the environment containing
this CLI and run the following from the repository root. The test uses a real
Envoy container and loopback CF and HTTP test doubles.

```sh
cd backend
IOC_TEST_PYTHON_GATEWAY=1 go test -count=1 -run TestLocalPythonEnvoy ./cmd/ioc-proxy-entrypoint
```

### One process with Plain Python, LangChain and LangGraph

Use the same `radar-python.yaml` for all three. Install the optional gateway
dependencies into the application's environment with
`python3 -m pip install './cli[gateway]'` from the repository root. Keep the
application's versions of OpenAI, LangChain, langchain-openai and LangGraph.
The CLI does not install these frameworks.

**Bind the entry points.** Pick stable keys from the YAML in trusted application
code. Apply `@as_agent` to a regular or async function before passing it to a
framework. Keep the application's existing instrumentation in place.

```python
from ioc_proxy_cli.runtime import as_agent
from langchain_core.runnables import RunnableLambda

@as_agent("analyst")
async def analyze(question):
    return await call_model(question)

@as_agent("researcher")
async def research(question):
    return await analyze(question)

chain = RunnableLambda(research)

@as_agent("supervisor")
async def supervise(state):
    return {"answer": await chain.ainvoke(state["question"])}

builder.add_node("supervise", supervise)
```

For LangChain 1.x agents, pass the middleware when constructing each agent.
It scopes both sync and async model and tool handlers. A separately decorated
tool or subagent temporarily takes its own identity.

```python
from langchain.agents import create_agent
from ioc_proxy_cli.runtime import agent_middleware

researcher = create_agent(model, tools=tools, middleware=[agent_middleware("researcher")])
```

**Connect each model client once.** Use both HTTP clients with ChatOpenAI.
Use the matching sync or async client with the OpenAI SDK. Reuse them across
agents and close them on shutdown. The reserved base URL is a placeholder.
Only the gateway manifest selects the upstream and the caller certificate.

```python
from ioc_proxy_cli.gateway_http import MODEL_BASE_URL, async_model_client, model_client
from langchain_openai import ChatOpenAI
from openai import AsyncOpenAI

with model_client() as sync_http:
    async with async_model_client() as http:
        options = dict(base_url=MODEL_BASE_URL, api_key=token, max_retries=0)
        model = ChatOpenAI(model=name, http_client=sync_http, http_async_client=http, **options)
        sdk = AsyncOpenAI(http_client=http, **options)
        # Run your graph or agent here while both clients are open.
```

The SDK transport requires an active OpenTelemetry activity for each request.
It accepts buffered JSON chat completions, forwards Authorization and API-Key,
and rejects other URLs, streaming and conflicting trace context. Pass
`"AI_GATEWAY_BASE_URL"` to both factories to use that declared provider.
For HTTP MCP tools, keep using `post_json("MCP_SERVER_URL", payload)` inside
the handler. Use `asyncio.to_thread` for blocking calls in async code.

**Try the full example.** Copy [app.py](examples/app.py) next to the YAML.
Set `OPENAI_API_KEY` and `MODEL_NAME` in addition to the gateway variables.
The example needs only the model provider, so you can omit `mcp_servers` and
`TOOLS_URL`. Configure the application's tracer provider at startup. If you
use the OpenTelemetry launcher, install `opentelemetry-distro` and
`opentelemetry-sdk`, then set `runtime.command` to
`[opentelemetry-instrument, python3, app.py]` and configure your existing
exporter. Run `up`, then `run`. The example makes three model requests, which
may incur provider charges. Expect analyst, researcher and supervisor in that
order on distinct activities within a single trace.

`current_agent()` returns the key for diagnostics. The previous scope is
restored on return, exception or cancellation. Await child tasks before
leaving the scope. Detached tasks inherit a copy of their creation context.
Only use regular functions or coroutines, without generators or deferred
execution. Agent keys are never inferred from prompts, graph state, node
names, request headers or telemetry attributes. Only functions marked with
`@internal_agent` request a separate CF decision for a local call. SDKs
without the gateway clients can still connect directly.

For the mixed-framework Docker test, add `IOC_TEST_PYTHON_FRAMEWORKS=1`
to the `go test` command above. The application's Python environment must
be on PATH. The test uses a LangGraph node, a LangChain runnable and a plain
Python function with concurrent model and MCP calls. It checks attribution,
denial and audit with local test doubles.

### Authorize selected internal Python calls

Add `internal_port: 18445` under `runtime` in [radar-python.yaml](examples/radar-python.yaml).
Choose a port distinct from the external listener. Keep the declared model
or MCP destination. The same setting works in a Python workload on Compose
or Kubernetes. Rebuild with `make python-runtime-images` and use the matching
CLI package in the application. Without this setting the listener stays off.

Start with an active OpenTelemetry SDK span. Bind the caller and mark each
function that needs a decision before it runs. Both keys must belong to
the same workload.

```python
from ioc_proxy_cli.runtime import as_agent
from ioc_proxy_cli.handoff import internal_agent, HandoffDenied

@internal_agent("researcher")
async def research(question):
    return question.strip()

@as_agent("supervisor")
async def supervise(question):
    return await research(question)
```

The wrapper creates a child span and requests authorization as the current
caller over mTLS. The gateway sends the identity pair and activity reference
to CF. Arguments and results stay in Python. A block raises `HandoffDenied`
before entering the target. Missing identity, invalid trace context and
authorization failures also prevent execution. After an allow, the wrapper
sets the target scope and restores the caller on return, error or cancellation.
Model and MCP requests within the function still go through Envoy separately.
Use the same wrapper on the Python callable behind a LangChain runnable or
LangGraph node. Ordinary calls remain outside this check.

### Containerized Python workloads

Use [radar-compose.yaml](examples/radar-compose.yaml) or
[radar-kubernetes.yaml](examples/radar-kubernetes.yaml) with the same agent
keys, CF registration options and provider/MCP definitions as the host example.
The application image must include the instrumented application, its framework
dependencies and this CLI's Python runtime. Configure its normal entry point
and model credentials in the application deployment. The gateway receives
the CF enforcement address and endpoint configuration. Keep secrets out of
endpoint URLs and gateway inputs.

The `workloads` array selects cooperative Python handling for Compose.
One entry implicitly owns all agents. For separate services, reference each
workload by name. For example, replace the runtime, workloads and agents in
the host YAML with these sections.

```yaml
runtime: {type: docker-compose, file: compose.yaml, project: radar-demo}
workloads:
  - {name: front, service: api}
  - {name: workers, service: worker}
agents:
  - {key: supervisor, workload: front, id: id-1}
  - {key: researcher, workload: workers, id: id-2}
  - {key: analyst, workload: workers, id: id-3}
```

Keep the state directory private and use a distinct installation name per
target. Set `IOC_CF_ENFORCEMENT_ADDRESS`, `MODEL_URL` and `TOOLS_URL` to
endpoints reachable from the gateway. Remove unused destinations. Run the
following commands with the selected onboarding file.

```sh
ioc-proxy-cli doctor -f radar-compose.yaml
ioc-proxy-cli plan -f radar-compose.yaml
ioc-proxy-cli up -f radar-compose.yaml
ioc-proxy-cli status -f radar-compose.yaml
ioc-proxy-cli down -f radar-compose.yaml
```

**Compose.** Prepare the three runtime images and the application images first. Select a
dedicated project with no existing containers for the selected services.
Use one replica per service on standard Compose networks. Start dependencies
outside the selected services separately. The CLI generates a private
override, waits for a gateway per service and starts the selected applications
using their native commands. The original Compose file stays unchanged.
Gateways publish no host ports. Each application gets a read-only bind mount
with its own logical keys and `IOC_PYTHON_CLIENTS`. Run the application as the
CLI user's numeric UID if needed to read the private client files. Exclude
`.ioc-proxy-cli` from source control and container build contexts. A bind
mount exposing the private state directory is rejected, even when read-only.
The CLI records the IDs of newly created Compose containers before starting them.
If startup times out, retry `up` with the same inputs. If a container
disappears, use `down` before recreating this installation. A missing or
mismatched ID for a present container stops the operation. Inspect the
project and the original receipt before resolving the conflict.

`down` removes the selected application and gateway containers after checking
engine, project, labels and recorded container IDs. It leaves networks,
volumes, other services and CF records in place. Store durable data outside
the containers. Use the original configuration to retry or remove partial
installations after a failed start.

**Kubernetes.** Select an existing Deployment,
one application container and its non-root UID per workload. Use a cluster
with native restartable init containers. Make Envoy and both installer images
available on each node or configure all three image references with
`proxy.images: pull`. Install
`kubectl` and build the matching operator binary on the CLI host with
`(cd backend && go install ./cmd/ioc-operator)`. Put the Go binary directory
on PATH. Check the configured context and namespace before deployment.

`plan` stays offline. `up` reads each Deployment using the explicit context.
The local operator renders a strategic merge patch for two short-lived
installers and a restartable `ioc-envoy` sidecar with an in-memory credential
volume mounted read-only into the selected
application container. The CLI submits the patch with UID and resource
version preconditions. This triggers a rollout. `status` checks the template
and replica counts. `down` submits the reverse patch and refuses changed
owned fields or a replacement Deployment. Check rollout completion separately.
This mode has no continuous operator reconciliation. It leaves the existing
Istio and OpenShell installation contracts unchanged.

Both runtimes rely on application cooperation. Verify enforcement and audit
with your CF after checking workload readiness. The Docker Desktop test
above accepts `IOC_TEST_PYTHON_COMPOSE=1` instead of the frameworks flag for
a two-service test with a local `python:3.12-slim` image. The Kubernetes
operator patch tests run in memory. Set `IOC_TEST_OPERATOR_RENDER=1` when
running `make cli-check` with the local operator on PATH to test the CLI
and binary together with simulated kubectl responses. For a live check,
the repository includes `scripts/integration/python_cf_live/run.py` with
`--minikube-profile`. Its README covers the isolated cluster, two Deployments,
CF audit verification and removal.

### Shared Python process experiment

Run `python cli/examples/shared_process_probe.py` from the repository root in a
separate environment with this CLI, Observe, LangChain and LangGraph installed. The
[probe](examples/shared_process_probe.py) models a LangGraph supervisor, a LangChain
RunnableLambda and an ordinary Python function in the same process. It uses
an in-memory trace exporter and simulated sends. These dependencies are optional.

With Python 3.12, Observe SDK 1.0.57 (checkout e867b4e), LangChain 0.3.25,
langchain-core 0.3.65 and LangGraph 0.5.3, four concurrent graph runs yielded
20 distinct activity spans. Both context and span `agent_id` were absent at all
20 async checkpoints, while the synchronous control exposed both. The workflow
name matched 16 times. When the analyst returned, the researcher still saw
`analyst`. Explicit task-local scope with token restoration matched all 20 times.

The local Python client binds a logical agent at invocation entry and restores
the prior scope on exit. It selects a client certificate per logical key.
Each interaction still needs its own activity span. A Python context
variable is cooperative and provides no isolation against other code in the
same process. This experiment neither authenticates identities nor applies
CF decisions. See [internal authorization](#authorize-selected-internal-python-calls)
for the optional gateway check.

### Native installation files

First check [agent onboarding prerequisites and environment variables](https://ioc-project.github.io/enforcement-proxy/quickstart/agent/).
The supported connection settings, activity metadata and adapter trust are required;
adding arbitrary agent containers is not automatic compatibility.

### Discover a new MAS from Compose

Run `ioc-proxy-cli init` in a trusted application directory and choose Docker
Compose. The wizard offers to inspect the Compose files. Review the project,
agents, MCP servers, providers, proposed connections and excluded services.
Cancelling the proposal leaves the installation and inputs unwritten.

For automation, `--discover` opts into saving a **new registration proposal**
without a prompt when using JSON, redirected output or `--non-interactive`.

```sh
ioc-proxy-cli init --discover --adapter envoy --name travel \
  --cf-address cfn:9003 --json
ioc-proxy-cli compatibility
ioc-proxy-cli plan
```

Discovery searches the current directory by default. To select another trusted
directory, pass a relative or absolute path with `--compose-dir`. This flag
implies `--discover`. The search stays in that directory.

```sh
ioc-proxy-cli init --adapter envoy --compose-dir ./my-app/compose
```

The CLI merges the files it finds in the following order. It accepts both
`compose` and `docker-compose` prefixes and either `.yaml` or `.yml`.

1. Base file, e.g. `compose.yaml`
2. Selected adapter, e.g. `compose.envoy.yaml` or `compose.openshell.yaml`
3. Shared override, e.g. `compose.override.yaml`
4. Selected adapter override, e.g. `compose.envoy.override.yaml`

Either a base file or the selected adapter file is sufficient. Other overlays
such as `compose.platform.yaml` and `compose.init.yaml` require explicit selection.
The wizard lets you change the file selection and merge order before rendering.
Automation stops if a layer has multiple matches or the required files are
missing. The discovery report and setup YAML retain the ordered paths.

For custom names, files spread across directories, or an additional platform
base, repeat `--compose-file` in merge order instead of using `--compose-dir`.
Explicit files replace the search.

```sh
ioc-proxy-cli init --discover --adapter envoy \
  --compose-file ./platform/docker-compose.yml \
  --compose-file ./my-app/compose.yaml \
  --compose-file ./my-app/compose.envoy.yaml
```

The CLI uses `docker compose config` with the selected adapter profile and
retains the rendered project name unless you specify `--project`. Supply any
required interpolation variables first. No services start or register with CF.

Discovery reads `A2A_HTTP_URLS` and `MCP_SERVER_URL` using exact Compose service
names. Review the proposed MCP transport (`streamable-http`) and endpoint.
`AI_GATEWAY_BASE_URL` and `OPENAI_BASE_URL` each select one model provider.
These are configured destinations. Shared environment blocks can declare
connections that are never used. Run compatibility and verify live traffic
separately.

To include an ingress agent with no recognized connections or exclude a helper,
add optional top-level hints to the same Compose file.

```yaml
x-ioc:
  roles:
    ingress: agent
    tools: mcp_server
    metrics: ignore
```

Hints refer to active services. An MCP server still needs a matching
`MCP_SERVER_URL`. Conflicts, unknown local targets or no supported connections
stop discovery before writing. Use explicit inputs for existing identities,
custom transports or canonical identities projected onto different services.

With external CF and no managed CE, review `setup.yaml` and the generated
`setup.inputs/registration.yaml`. Set `platform.cf_address` before planning if
omitted. The CLI creates an optional runtime overrides file unless you pass
`--env-file`. Keep credentials outside Compose hints and registration. The
registration contains MCP URLs, so use credential-free endpoint paths.

### Discover a new MAS from Kubernetes manifests

Run `ioc-proxy-cli init` in a directory containing rendered Kubernetes manifests.
Choose Kubernetes and **Inspect rendered Kubernetes manifests in this directory**.
Review the namespace, Service mappings, agents, MCP servers, model providers,
connections and excluded Deployments. Cancelling leaves no setup or inputs.

These commands select the current directory, another directory or individual
files. Use one command per installation.

```sh
ioc-proxy-cli init --infra kubernetes --discover --adapter envoy
ioc-proxy-cli init --manifest-dir ./rendered --adapter envoy --context travel
ioc-proxy-cli init --adapter envoy --context travel --namespace agents \
  --manifest-file ./app/deployments.yaml --manifest-file ./network/services.yaml
```

Both manifest flags select Kubernetes and imply `--discover`. JSON mode,
redirected output and `--non-interactive` save the local proposal without a
prompt. Discovery reads visible `.yaml`, `.yml` and `.json` files directly in
the selected directory, skipping symlinks and subdirectories. Explicit files
replace the search. Multi-document YAML and Kubernetes Lists work. Render Helm
charts or Kustomize overlays first. The CLI records absolute paths in
`proxy.application_files` for subsequent compatibility checks.

Discovery matches `apps/v1` Deployments and `v1` Services in a single namespace.
When several namespaces are present, the wizard asks which one contains the MAS.
Use `--namespace` to skip the prompt, select one in automation, or supply a
namespace omitted from the manifests. Cancelling leaves the files unchanged.
For `A2A_HTTP_URLS` and `MCP_SERVER_URL`, the Service selector must match the Pod
template labels of exactly one Deployment. Use local Service names such as
`worker`, `worker.agents`, `worker.agents.svc` or `worker.agents.svc.cluster.local`.
Use credential-free MCP URLs because registration stores the endpoint.

For Envoy, the CLI includes an ingress agent when `MODERATOR_URL` or a
setting ending in `_MODERATOR_URL` points to a local Service that selects
another known agent. The preview shows this mapping separately from the
A2A, MCP and model connections. This rule does not apply to OpenShell.
Repeat `--agent-deployment NAME` to include additional agents explicitly.

For `AI_GATEWAY_BASE_URL` and `OPENAI_BASE_URL`, a Secret or ConfigMap key
reference identifies the provider setting. The preview flags the endpoint for
verification. Discovery never fetches referenced values or expands `envFrom`.
Provide explicit local A2A and MCP URLs. Conflicting roles, duplicate resources
and unresolved Service targets stop discovery before any files are written.

Review `setup.yaml` and `setup.inputs/registration.yaml`. Supply the cluster
context, CF address and qualified proxy values before deployment. Pass
`--values-file` to reuse existing values or complete the generated starter.
Run `ioc-proxy-cli compatibility` and `ioc-proxy-cli plan` to check the proposal.
Discovery never contacts the cluster or registers with CF. Actual routing
and enforcement require separate live qualification.

### Configure explicit inputs

For a noninteractive Compose setup, supply the files you already own:

```sh
ioc-proxy-cli --config setup.yaml init --non-interactive \
  --name travel --adapter envoy --infra docker-compose \
  --platform external --platform-env platform.env \
  --mas existing --identity-file identities.yaml \
  --env-file runtime.env --compose-file compose.yaml --project travel \
  --images pull
```

Repeat `--compose-file` for native overrides. To register instead, select
`--mas register --registration-file registration.yaml`. For Kubernetes, select
`--infra kubernetes` and supply `--values-file proxy-values.yaml`, the provider,
context and namespace settings. Review generated YAML before `up`.

Paths in the installation YAML resolve relative to that file. Files passed directly
to `init` flags are resolved from the current working directory and must already
exist. `--env-file` selects the proxy runtime environment; `--platform-env` selects
the CF/SCOPE environment.
They can contain different container-facing and helper-facing addresses. Keep
credentials in protected environment files, environment variables or Kubernetes
Secrets. Dotenv files are parsed literally and are never evaluated as shell code.

`--config` and `--json` work before or after the subcommand. Redirected output,
`--json` and `--non-interactive` never prompt; supply explicit choices.
`NO_COLOR` and `--no-color` disable colors.

## Installation choices

This table describes the v1 `setup.yaml` generated by `init`. For v2
`ioc.yaml`, see [native Compose](#one-onboarding-file-for-compose-and-envoy)
or [OpenShell](#openshell-with-one-yaml). V2 uses `runtime.type` and
`proxy.adapter` and keeps the MAS members in the onboarding file.

| Setting | Choices |
|---|---|
| `adapter` | `envoy`, `openshell` |
| `infra` | `docker-compose`, `kubernetes` |
| `kubernetes.provider` | `existing`, `minikube` |
| `platform.mode` | `external`, `managed` |
| `mas.mode` | `existing`, `register` |
| `ce.mode` | `none`, `existing`, `managed`, `custom` |
| `proxy.images` | Compose proxy runtime: `pull` published images, `local` images already built/acquired |
| `proxy.check_compatibility` | Boolean; enabled by new installations to check inputs before enrollment |
| `proxy.application_files` | Rendered Compose model or Kubernetes manifests; also enables the pre-enrollment check |

`--images local` selects existing images for the Compose proxy runtime. It does
not control managed CF/SCOPE or CE image acquisition, or Kubernetes pull policies.
Build custom images in their owning projects before running setup. Select qualified
image tags or digests that implement the bundled runtime contract; default image
names do not establish compatibility. `images` lists Compose image/tag overrides;
on Kubernetes it reports only the values file’s top-level `images` and
`operator.image`. Inspect `operator.runtime` separately for adapter image settings.

Choices are saved per installation. `up` does not invent identities or silently
choose another cluster. Update runtime settings in the owner configuration and
rerun `up` within the recorded installation scope. Changes to that scope, including
dependency modes and dependency deployment-file contents or paths, are rejected
by the ownership receipt. Private generated state is not an editing interface.

If a configuration still has state under `.ioc-scaling/<name>`, the CLI
requires an explicit `state_directory`. Verify ownership of the existing state
before selecting a directory and retrying the installation.

## Declarative selection files

An optional user-supplied YAML file can collect reusable selections:

```yaml
schema_version: 1
name: travel
defaults:
  platform:
    mode: external
    cf_address: cfn:9003
  mas:
    mode: existing
  ce:
    mode: none
deployments:
  docker-compose:
    mas:
      identity_file: identities-compose.yaml
    proxy:
      project: travel
      compose_files: [compose.yaml]
      env_file: runtime.env
  kubernetes:
    mas:
      identity_file: identities-kubernetes.yaml
    kubernetes:
      provider: existing
      context: travel-dev
      namespace: travel
      operator_namespace: travel-system
      release: travel-proxy
    proxy:
      values_file: proxy-values.yaml
      application_files: [rendered-workloads.yaml]
adapters:
  envoy: {}
  openshell: {}
```

```sh
ioc-proxy-cli init --non-interactive --profile ./application.yaml \
  --adapter envoy --infra docker-compose
```

`--profile` accepts a file path. The CLI ships no built-in application profiles.
Profile paths resolve relative to the profile file, even when the resulting
installation is written elsewhere. This includes ordered `platform.env_files` and
`ce.env_files` lists and their `project_directory`; list order is preserved so later
environment files keep their override precedence. Deployment and adapter sections can override
defaults. Selection files contain declarative inputs and cannot run hooks or shell
commands. Unlike starter initialization, profile initialization validates an `up`
plan before writing the configuration, so selected input files and complete
identities or registration mappings must already exist. It does not generate
starter inputs. Input-file flags such as `--env-file` cannot be combined with
`--profile`; put those paths in the selection file.

## Check application compatibility

Run `ioc-proxy-cli --config setup.yaml compatibility` before enrollment. It accepts
existing identities or a registration manifest, so a MAS need not be created to
check integration. The report lists candidate A2A, MCP `tools/call` and model
Chat Completions connections, blockers and unverified application obligations.

For Compose, it resolves native files and ordered environment files with
`docker compose config`; no daemon, images or services are accessed. For
Kubernetes, supply rendered manifests, including namespaces:

```sh
ioc-proxy-cli --config setup.yaml compatibility --input-file rendered-application.yaml
```

Repeat `--input-file` for Kubernetes or set `proxy.application_files` in setup.yaml.
Paths resolve relative to setup.yaml. Compose snapshots must contain one complete
rendered model, including overrides. Kubernetes supports multiple YAML documents
or a native List. Without a snapshot Kubernetes inputs are unknown; cluster
Secrets are never read. Source Helm templates are not rendered by this command.

Known blockers produce `blocked` and exit 2 (JSON mode retains the report in
`data`). Otherwise status is `needs-verification`: URLs cannot prove client TLS,
activity metadata, timely pre-decision evidence, image ABI or containment.
Inherited image healthchecks and unresolved valueFrom/envFrom remain unknown.
In-process calls, MCP stdio and arbitrary web traffic are outside automatic
integration. The command never certifies live enforcement.

OpenShell Docker checks unsupported service/network/privilege settings, required
healthy sandbox dependencies, consistent replica counts (1–64; MCP exactly one),
fixed IPv4 TCP publications, plain-HTTP local A2A/MCP routes and a shared MCP
control/call endpoint. OpenShell environment values must fit 8192 bytes without
NUL, CR or LF. Inherited image probes and CMD-SHELL resolution still require image
qualification. A2A peer maps require unique keys.

Kubernetes adapters select Deployments in the configured namespace. Envoy requires
visible application HTTP URLs; HTTPS model upstreams need matching
`ioc.cisco.com/provider-tls-origination` Pod annotations with an inspected HTTP
application endpoint. OpenShell additionally checks stateless single-container
Linux settings, digest images, explicit commands and exec readiness probes.
Its explicit environment values expand `$(VAR)` in declaration order; references
requiring cluster dependencies remain unknown. The Envoy planner requires literal
connection settings. Empty
documents in rendered Helm YAML are accepted; a supplied snapshot with no selected
workloads is a blocker, rather than an uninspected installation.

New `init` installations enable `proxy.check_compatibility: true`. The same check
runs before `up`, `proxy-up` or `enroll` makes native or management changes.
`proxy.application_files` also enables it. Known blockers stop enrollment;
unknowns are returned with the lifecycle result and require qualification.
Existing configurations without either option retain their prior behavior.
`doctor` and `plan` remain offline previews and do not run Compose.

## Track live qualification separately

`compatibility` is **static analysis** (`analysis: static`). Its existing `status`
and `qualification: not-run` describe this invocation, not the history of an
installation. `needs-verification` can coexist with a successful prior campaign.
The separate `live_qualification` object reports locally associated evidence;
it never clears static blockers or authorizes enrollment. An explicit
`compatibility --input-file` override reports `not-compared` for live evidence,
because that alternate snapshot is not the installation's recorded input set.

The `qualification` command does not deploy, contact CF, query a cluster/daemon,
or run a live test. Compose input resolution can invoke `docker compose config`.
It associates **owner-reported** campaign results with local input fingerprints.
Only the owner/scenario verifier can establish that the observations came from
real execution; a JSON report, checksum or matching configuration is not an
attestation of enforcement or of currently running image versions.

Before running a campaign, create a scope file, for example `scope.json`:

```json
{
  "schema_version": 1,
  "flows": [
    {"source": "coordinator-id", "destination": "worker-id", "protocol": "a2a", "operation": "message:send"},
    {"source": "worker-id", "destination": "tool-id", "protocol": "mcp", "operation": "tools/call"}
  ],
  "exclusions": ["MCP content inspection, response gating, model/web and internal calls"],
  "versions": {
    "application": "REPLACE_WITH_EXACT_REVISION_OR_DIGEST",
    "proxy": "REPLACE_WITH_IMAGE_DIGEST",
    "cf": "REPLACE_WITH_IMAGE_DIGEST",
    "ce": "REPLACE_WITH_IMAGE_DIGEST"
  },
  "inputs": ["runtime-images.json", "ce-policy.json"]
}
```

Use actual canonical IDs and immutable version references, not these example
placeholders. `inputs` must list additional files affecting the campaign, such as
runtime inventory, policies, external dependency configuration or certificates.
Paths in this list are relative to the scope file. Declare meaningful exclusions;
this is a qualification of selected flows, not of all application traffic.

```sh
ioc-proxy-cli --config setup.yaml qualification snapshot --scope-file scope.json
```

Keep the returned `snapshot_id`. The private snapshot binds the exact installation
path, adapter/infrastructure, CLI version and resource manifest, configuration,
explicitly configured input files/local charts, available canonical identity file,
rendered application model and the scope/version inputs. File contents and rendered
environment values are hashed, not copied into the receipt. Scope/versions are
retained as metadata: do not put credentials in them. Snapshot creation writes
only local qualification state, and never reports a successful campaign.

Run your existing live verifier separately, under its own deployment authorization.
Then create a campaign report next to its evidence artifacts:

```json
{
  "schema_version": 1,
  "snapshot_id": "REPLACE_WITH_RETURNED_SNAPSHOT_ID",
  "campaign_id": "example-envoy-campaign",
  "completed_at": "2026-12-14T12:00:00Z",
  "result": "passed",
  "checks": {
    "allow": "passed", "deny": "passed", "cf-failure": "passed",
    "recovery": "passed", "audit": "passed", "pre-decision-evidence": "passed"
  },
  "artifacts": ["evidence.json", "scope-sdk-events.json", "predecision-checks.json"]
}
```

Use the actual completion timestamp and observations. Failed campaigns use
`result: failed`; check outcomes can be `passed`, `failed` or `not-run`.
A passed campaign requires all six named checks to pass within its declared scope.
Artifacts are local files relative to the report. They must remain available for
subsequent integrity checks. Existing demo `evidence.json` is an artifact, not
this report schema; do not replace the raw verifier output with a declaration.

```sh
ioc-proxy-cli --config setup.yaml qualification record --evidence-file campaign.json
ioc-proxy-cli --config setup.yaml qualification status
ioc-proxy-cli --config setup.yaml compatibility
```

Recording requires an existing snapshot from this installation, unchanged current
inputs and a completion time after capture and not in the future. It hashes the
report and artifacts, retains historical receipts and atomically selects the latest
campaign. An older campaign cannot replace a newer one. Old campaigns without a
pre-campaign snapshot remain external documentation; this command does not retrofit
them to a newly captured configuration.

| Live evidence status | Meaning |
|---|---|
| `not-recorded` | No campaign is associated locally; nothing is inferred about external records |
| `matching` | Recorded local inputs still match; inspect `result`, `checks`, `scope` and campaign time |
| `stale` | Installation path, configuration, CLI/resources, application, versions or scope inputs changed |
| `invalid` | A retained snapshot, report or evidence artifact changed |
| `unverifiable` | Required local data is missing, malformed or cannot be rendered/verified |
| `not-compared` | Compatibility used alternate `--input-file` inputs |

`matching` plus `result: failed` is a failed campaign, not qualification success.
`runtime_checked` is always `false`: unchanged local files cannot detect an
out-of-band runtime update, mutable image tag, remote policy change or changed
Kubernetes Secret. Refresh the declared version/input observations and rerun the
campaign when those change. No automatic expiry or broader coverage is inferred.
Status reads do not create state; explicit snapshot/record operations store private
files under the installation's `qualification/` state directory. Successful command
exit means the local operation succeeded; consumers must inspect the returned
status and campaign result. Invalid recording inputs fail without selecting a new
campaign. The library equivalent is `Setup(config).run('qualification',
qualification_action='status'|'snapshot'|'record', scope_file=..., evidence_file=...)`.

## Existing MAS

Set `mas.mode: existing` and supply the complete `mas.identity_file`.
[examples/identities.yaml](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/identities.yaml) shows agent, MCP and external
provider mappings. IDs are opaque registered identifiers; MCPs retain their MCP
resource IDs. A MAS ID alone is insufficient.

Workload references select exact resources:

```yaml
# Compose
workload_ref: compose:travel/service:planner
# Kubernetes
workload_ref: kubernetes:agents/Deployment:planner
```

The workspace is `default`. The CLI requires nonempty workload mappings; use
`down` for retirement. Supply correct CFN membership and current physical
workload names. The runtime does not infer registered identities from display
names, endpoints or URLs.

## Register a MAS

With [v2 Compose](#one-onboarding-file-for-compose-and-envoy), `up` registers
the agents, tools and providers declared in `ioc.yaml`. Managed mode binds
the default workspace first. External mode requires an existing binding.

With v1 `setup.yaml`, set `mas.mode: register` and fill `mas.registration_file` using
[examples/registration.yaml](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/registration.yaml). Select an explicit
`platform.cfn_id` or exact unique online `platform.cfn_name`. The default
workspace must be bound to that CFN.

```sh
ioc-proxy-cli request /api/cognition-fabric-nodes --json
ioc-proxy-cli bind-workspace --dry-run
ioc-proxy-cli bind-workspace
ioc-proxy-cli register --dry-run
ioc-proxy-cli register
```

`bind-workspace` binds an unbound workspace or keeps its matching binding. It
refuses to replace another CFN's binding. Managed platforms can opt into this step
with `platform.bind_workspace: true`; starters enable it. A changed managed
binding triggers a CFN restart; external platform owners handle their own reload.

Registration generates canonical agent/provider IDs, captures server-assigned MCP
IDs and writes identities, `mas-id` and a private creation receipt. The MAS name
receives an operation UUID suffix to establish ownership. Repeated registration
resumes the same operation. Changed inputs require a new installation/operation.
If the creation response was lost, recover using the exact owned ID:

```sh
ioc-proxy-cli register --recover-mas-id EXACT_OWNED_MAS_ID
```

Keep the receipt and identity artifacts; deleting state and registering again can
create a different MAS.

## Docker Compose proxy

Set `proxy.compose_files` to your native MAS Compose files, `proxy.project` to its
exact project and `proxy.env_file` to the protected runtime environment.
`platform.cf_address` must be reachable from enforcement containers. Fill
`runtime.env` with qualified images, CF connection/TLS and adapter settings; see
the [runtime environment sample](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/src/ioc_proxy_cli/assets/proxy/deployments/compose/enforcement-proxy-runtime/integration.env.sample).
The CLI overwrites `CF_ENFORCEMENT_ADDRESS` with `platform.cf_address` in both
Compose and Helm inputs; configure that endpoint in `setup.yaml`.
OpenShell also needs its authenticated gateway and middleware settings.

`up` delegates enrollment to the bundled public installation controller. The
controller generates adapter routes, credentials, bindings and workload steering;
persistent state lives in its native Docker volume. Supply the actual application
services and supported transport integration in your Compose files.

Selected Linux application images need the supported POSIX tools and process
metadata (`/bin/sh`, `/bin/sleep`, `/bin/readlink` and `/proc`), a private PID
namespace and an effective application healthcheck from the image or Compose
service. The controller generates adapter probes and waits for application
readiness before activation. OpenShell replaces enrolled containers with native
sandboxes and rejects unsupported Compose features, including custom application
mounts and network/PID sharing; arbitrary Compose compatibility is not implied.

## Kubernetes and Minikube

Set `kubernetes.context`, `namespace`, `operator_namespace` and `release`
explicitly. The CLI does not change the current kubectl context. Set
`proxy.values_file` to your installation values; see
[examples/proxy-values.yaml](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/proxy-values.yaml). The helper merges
canonical identities and applies the bundled public proxy Helm chart against your
existing workloads. Secret values belong in Kubernetes Secrets.

If Helm times out during enrollment, keep the installation state directory.
Retry the same enrollment, or run `ioc-proxy-cli --config setup.yaml retire` to
retire a partially applied identity. The CLI compares the pending and previously
applied identities with the Helm-owned live ConfigMap and conditionally patches
the observed UID, resource version and data.

Envoy requires a compatible Istio/CNI setup, enforced NetworkPolicy, telemetry
provider, qualified release-bundle ConfigMap and an installed, qualified
[node guard](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/node-guard/README.md#installation-inputs).
Supply its signing Secret/public key, immutable artifacts, CNI and DNS settings
before enrolling protected workloads. OpenShell requires a compatible containerd cluster
with Strict supplemental-groups support, installed Agent Sandbox and demonstrated
CNI/NetworkPolicy enforcement. Supply digest-qualified OpenShell client and
middleware images. Set `openshell.cniQualified` and
`openshell.agentSandboxInstalled` only when you have established those facts.

`kubernetes.provider: minikube` starts the selected local profile with configured
resources (defaults: 6 CPUs and 8192 MiB; OpenShell: 8 CPUs and 10240 MiB).
OpenShell startup selects containerd and Kubernetes v1.35.1 with Calico; it does
not install Agent Sandbox or establish Strict support and network isolation.
Adapter prerequisites and release qualification remain explicit inputs.

After Helm applies, `up` waits for the desired workload bindings, current identity
revision, observed/applied generation and unexpired runtime grants. A running Pod
alone does not establish activation. Adapter transitions retain the native
controller's restrictions; OpenShell retirement waits for native-resource cleanup.

## Optional CF and SCOPE

For [native Compose v2](#one-onboarding-file-for-compose-and-envoy), choose
`platform: {mode: managed}` with `mas: {mode: register}` and a managed
Template CE. The CLI creates `.ioc-proxy-cli/<name>/platform.env` on first
use. Omit `platform` to use external CF and supply endpoints through `fabric`
or the documented environment variables.

### Platform options in setup.yaml v1

With `platform.mode: external`, supply existing management, CF and SCOPE endpoints.
Management authentication uses the variable named by `platform.token_env`
(default `IOC_PROXY_CLI_TOKEN`); `init` does not save tokens.

With `platform.mode: managed`, the package supplies CF/SCOPE Compose resources and
a Kubernetes platform chart, including their databases and initialization assets.
Bundled Compose publishes APIs, OTLP and diagnostic ports on `127.0.0.1` only.
The event exporter is internal. Container peers use
service DNS on the platform network. Remote clients require an explicitly secured
deployment, not the default local recipe; customize `platform.compose_files` for
that deployment rather than exposing unauthenticated internal services.
Fill `platform.env_file` for the bundled Compose or Kubernetes platform; the
Kubernetes recipe derives its credentials Secret and runtime settings from this
file. Working files are materialized privately under the installation state
directory. For Compose, use the MAS's project/network or configure cross-project
networking explicitly.

Use `SCOPE_API_IMAGE` or `SCOPE_REGISTRY` / `SCOPE_API_IMG_TAG` in
`platform.env_file` to select the [SCOPE CF integration API](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/dependencies.md#scope-cognition-fabric-integration).
`SCOPE_ANALYTICS_API_IMAGE` and `OXP_API_IMAGE` remain full-image compatibility aliases.
`SCOPE_IMG_TAG` selects normalization; `SCOPE_EVENT_EXPORTER_IMG_TAG` or
`SCOPE_EVENT_EXPORTER_IMAGE` selects the bundled event exporter. The API service is
`ioc-analytics-api`; the public `platform.oxp_url` field remains compatible.

Only normalization runs in the background. The exporter receives OTLP logs and
defaults to no callbacks. Compose owners can supply `EVENT_EXPORTER_CONFIG_FILE`;
standalone Helm owners can override `platform.configs.event-rules.yaml`.
See the [migration notes](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/dependencies.md#existing-deployment-migration)
before reusing an existing platform; preserve its state and credentials.

Kubernetes creates platform credentials once. It rejects an existing Secret with
conflicting installation scope or stable database/authentication credentials;
matching credentials are reused, and other settings use a concurrency-checked
update. Reuse the original `platform.env` and installation state when restarting
against retained platform data. `platform.timeout` sets platform readiness and
bundled Kubernetes Helm/job waits in seconds (positive integer, default `900`).
Managed platform startup requires the selected `platform.env_file` to exist on
both Docker and Kubernetes. A missing file makes `doctor` unready and rejects
`up`/`platform-up` before mutation, including Secret preparation or replacement.
Restore the original file with its provider credentials; do not substitute an
empty file for lost configuration. Kubernetes retirement does not require the file.

You can select custom `platform.compose_files`, or a Kubernetes `chart` with
`values_files`, or `manifests`. Kubernetes `namespace` and `release` scope the
platform; custom deployments must also declare the `workloads` to stop, such as
`[deployment/ioc-scale-cfn-svc, deployment/ioc-analytics-api]`, before installation.

```sh
ioc-proxy-cli platform-up --dry-run
ioc-proxy-cli platform-up
ioc-proxy-cli platform-stop
```

`platform-up` starts the complete managed CF/SCOPE platform independently. It does
not register a MAS, deploy a CE or enroll proxy workloads. `platform-stop` stops
platform workloads while retaining databases' persistent volumes and other data.

The bundled Kubernetes platform readiness check uses the selected Kubernetes API
service proxy. Registration, workspace binding and CE association still use the
helper-facing `platform.management_url`; expose that endpoint to the helper when
needed. `platform-up` does not start Minikube; that step belongs to `up`.

Management/SCOPE URLs are helper-facing. Container-facing CE endpoints can differ:
set `ce.cfn_url` and `ce.oxp_url`; the built-in platform uses native service names.

## Optional Cognition Engine

A managed [v2 Compose stack](#one-onboarding-file-for-compose-and-envoy)
requires `ce: {mode: managed, type: template, decision: allow}` or the
same selection with `decision: deny`. The default decision is `allow`.
For external CF registration, use `ce.address` and optional `ce.readiness_url`
to associate an existing engine. Omit `ce` for platform-owned associations
and when using existing identities.

### Engine options in setup.yaml v1

- `none`: leave deployment and association to the platform owner.
- `existing`: associate an exact `ce_id` already online on the selected CFN.
- `managed`: deploy a published CE image with an explicit `image`, `policy_file`,
  advertised gRPC `address` and `health_url` ending in `/healthz`.
- `custom`: supply native `compose_files` or a Kubernetes `chart`/`manifests`.
  The CE implements CFN's registration, contract and readiness behavior.

The managed recipe expects its CE image to consume the generated CFN/SCOPE,
identity and policy environment settings, serve HTTP readiness at `/readyz` on
port 18000 and gRPC on port 18001. Compose also requires `wget` for the generated
healthcheck. Use `custom` for a different deployment contract. For managed
Kubernetes CE deployment, its namespace must already exist.

Custom Kubernetes charts and manifests require `ce.workloads` (or
`platform.workloads` for a custom platform) before `up`, `ce-up` or `platform-up`.
Supply a nonempty list of exact `resource/name` references, such as
`[deployment/policy-engine, statefulset/policy-cache]`, in the component namespace.
Each resource must support `kubectl scale`; group-qualified resource types are
allowed. Bare kinds, selectors, wildcards and CLI flags are rejected. List all
intended retirement targets: the CLI does not infer them from a chart or manifest.
The targets become part of the installation receipt and cannot be added or changed
later to repair an incomplete retirement plan. Bundled recipes derive their own
targets and do not require this setting.

```sh
ioc-proxy-cli ce-up
ioc-proxy-cli associate-ce
```

`ce-up` starts `managed` or `custom` deployments; it does not register a MAS or
associate the CE. Managed mode needs the canonical identity file already present.
Compose CE retirement stops only `ce.service` (default `<name>-ce`), the same
service selected by `ce-up`; other services in shared Compose files are not stopped.

Association checks the exact MAS/workspace, selected online registration and CE
health. Without `ce_id`, select an exact `address` and `type` (default `CASA`)
matching one online CE on the chosen CFN. Use `ce.readiness_url` if the advertised
health URL is unreachable from the helper. Managed Kubernetes CE health uses the
selected service API proxy. Compose `http_port` defaults to loopback port 18000;
`ce.ports` supports native port mappings.

Supply your intended policy; starter rule arrays are empty. Entire JSON string
values such as `@identity:planner` resolve from registration manifest keys;
existing identities can provide `ce.identity_aliases`. Changed policy/MAS inputs
recreate or roll out the CE; identical inputs retain the generation. Functional
enforcement still requires an appropriate platform CE association when helper CE
management is `none`.

## Inspection and retirement

```sh
ioc-proxy-cli config
ioc-proxy-cli status --json
ioc-proxy-cli logs --component proxy --tail 100
ioc-proxy-cli port-forward --service api --local-port 19000 --remote-port 9000
ioc-proxy-cli down --dry-run
ioc-proxy-cli down
```

The logs example above selects the Compose proxy controller. Kubernetes logs
require an exact `--service` deployment name; Compose CE/platform logs also require
a service name. Kubernetes logs and port forwarding use the selected component’s
namespace (`operator_namespace` for `proxy`). `port-forward` is Kubernetes-only;
replace `api` and the ports with an actual Service in that scope. Logs are explicit
component output and may contain application content. `request` supports GET reads
under `/api/`, with a 4 MiB response limit and no query strings, redirects or
traversal. It redacts credential-shaped JSON fields.

`plan` and lifecycle `--dry-run` preview changes without management requests,
image acquisition or native commands. Supported plan actions are `up`, `down`,
`proxy-up`, `proxy-down`, `enroll`, `retire`, `register`, `bind-workspace`,
`associate-ce`, `ce-up`, `apply-platform`, `platform-up`, `platform-stop` and
`platform-restart`; select one with `plan --action ACTION` (default `up`).
These choices come from the [command parser](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/src/ioc_proxy_cli/cli.py);
`plan --help` lists them.

Inspection commands do not accept `--dry-run`. `plan --dry-run` is equivalent
to `plan` and uses the selected `--action`. The Python API likewise rejects
`dry_run=True` for actions without a supported preview.

`doctor` checks local tools, input files and bundled resource integrity; it does
not establish live service or network qualification. Inspect its `ready` field and individual checks: an unready
diagnostic still returns exit status 0 and `ok: true`. Run application-specific
enforcement checks with your MAS's tools.

`down` retires proxy bindings and stops a `managed` or `custom` CE deployment.
It retains platform services, databases, volumes, MAS registrations and application data. Kubernetes
keeps the controller/shared runtime and publishes empty desired membership;
protected interception can remain until native workload replacement. Changed
installation/dependency scopes are rejected during retirement. Keep private state
intact so ownership checks can protect unrelated resources.

### Docker engine ownership

Compose installation receipts record the actual daemon ID returned by
`docker info --format '{{.ID}}'`. Every mutating lifecycle command checks it before
running any deployment or management steps. Changing `DOCKER_CONTEXT`,
`DOCKER_HOST` or the current context to another daemon is rejected, even when
project and service names match. Context aliases for the same daemon are allowed.
An unavailable daemon or missing ID also fails closed. `plan`, lifecycle dry runs
and default `doctor` remain offline. Only explicit `doctor --live` probes the installed Python gateways.

Legacy receipts without `docker_engine_id` fail closed and are never automatically
upgraded from the currently selected daemon. Keep the original receipt and state;
do not delete or edit them to bypass the check. Recover the original engine and
verify ownership using backups and native deployment evidence. For a legacy
installation, an owner must retire the exact verified resources with native
tooling, retain the old state as a backup, then initialize a new installation with
separate state before redeploying. There is no automatic legacy adoption command.

## Application-owned setup sequencing

### Start a demo with the CLI

The [standalone examples](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md)
use the same native registration and enforcement path as other applications.
The Compose demos select a local development platform. Use Docker Desktop
and the CLI from this revision. Example MAS needs no environment file.
For NOA, set `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY` in a private
`.env`. Run these commands from one application directory.

```sh
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
```

Send a request and check CFN audit and SCOPE as shown in the
[demo guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#single-file-onboarding).
Run `ioc-proxy-cli down -f ioc.yaml` to retire enforcement and stop the
managed CE and ingress. Run `ioc-proxy-cli platform-stop -f ioc.yaml`
to stop the managed platform and retain its data. Skip `platform-stop`
when using [external CF](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#use-an-existing-cf).

Without `-f` the CLI uses `setup.yaml` first and otherwise `ioc.yaml`. Initialization
still writes `setup.yaml`. Use explicit `-f` when switching configurations.
Only run trusted Compose projects. Version 2 native Compose supports optional
`runtime.build: true` to run `docker compose build` before registration on `up`.
For OpenShell builds, set an explicit `image` tag on each built service. Use a
tag independent of `COMPOSE_PROJECT_NAME`. The CLI builds under a separate
Compose project so sandboxes inherit build labels distinct from the application's
runtime labels. The default uses existing application images. Optional Envoy
`runtime.ingress` maps an agent service to a trusted, dedicated ingress service.
The CLI refuses an unowned ingress before startup and checks container IDs before
stopping it on shutdown. Keep existing application-owned peers under their
original owner with `RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS`. The native controller must be
able to resolve application settings from the project's private `.env` on every
reconciliation, including after the calling shell exits.

With external CF, native `mas.mode: register` accepts an optional `ce` mapping. Set `ce.address`
to the enforcing address of one online CASA engine on the selected CFN. Set
`ce.readiness_url` if the registered health URL is unreachable from the CLI.
The CLI checks the MAS membership before association. Omit `ce` for externally
managed associations. External registration requires a bound workspace.

For native Envoy Kubernetes select `runtime.type: kubernetes`, a context and
namespace, and use `deployment` for each member. Supply `proxy.values_file`
with administrator-qualified Helm values (an absolute path or a full environment
reference works). Optional `runtime.manifests` are compatibility inputs only.
The application owner deploys the MAS. The CLI installs the proxy and retires
its exact identity source. Python workloads still use the `workloads` form.

For native Kubernetes with either adapter, an optional positive integer
`proxy.timeout` sets the wait in seconds for each Helm upgrade, binding
activation and retirement. The defaults are 300 seconds for Envoy and
600 seconds for OpenShell. For example, add `timeout: 900` under the existing
`proxy` key for clusters with slower sandbox startup. A timeout leaves the
installation available for inspection with `ioc-proxy-cli status`.

With the matching operator, Envoy bindings with outbound identities stay in
`Prepared` until every replica has the current identity mounted in the proxy.
This check runs during activation. It requires no extra CLI privileges.

### Third-party application launchers

Only install launchers
from trusted sources. A version 2 document with `runtime.lifecycle: application`
selects an installed Python entry point in the `ioc_proxy_cli.launchers` group by
`runtime.launcher`. The CLI requires exactly one match. It accepts no shell
commands in these documents. The launcher receives the validated configuration,
the action and a `dry_run` keyword. It returns a dictionary, keeps diagnostic
output on stderr and must leave the installation untouched for previews.
The standalone examples require no launcher.

### Private staged operations

The isolated qualification drivers check the installed lifecycle contract before
mutation. Install the matching CLI revision before running those tests.

Lifecycle contract 4 lets a launcher maintain one private `ioc.yaml` with
`version: 2` and `runtime.lifecycle: staged` across its native operations. The
launcher records its Compose project or Kubernetes context, the current fabric
connection, MAS identity path, adapter and native inputs. During registration
it declares the agents, MCP servers and providers in that document. After
registration the proxy uses the saved identity. Forwarded management ports
can change without replacing the registered MAS.

Use the public application YAML above for the complete startup sequence. A direct
`up` on the private staged document is rejected because the launcher must prepare the
CE, check stopped workloads and control their activation. To preview one step,
use `ioc-proxy-cli --config /path/to/ioc.yaml plan --action register` during
registration or run `compatibility` after the proxy inputs are available.
The standard v2 quickstarts keep their ordinary `up` workflow.

`proxy-up` enrolls existing canonical identities after the application owner has
prepared its platform, CE and adapter prerequisites. `proxy-down` retires that
proxy. Both commands support `--dry-run` and the public `plan --action` interface.

Kubernetes applications that prepare stopped workload templates can use `enroll`,
verify their prepared templates, activate the applications and verify current
runtime grants. `enroll` returns `phase: Enrolled` and `activation_pending: true`.
For ordered shutdown, `retire` requests empty membership and returns
`phase: RetirementRequested` and `retirement_pending: true`; the application owner
then drains its workloads and verifies completed retirement. Ordinary `up` and
`down` wait for activation and retirement respectively.
Kubernetes retirement verifies the Helm-owned identity source and updates only its
membership using atomic UID, resourceVersion and data preconditions. Owners that
have already observed the source pass `--expected-source-file /absolute/source.json`
to retain that exact observation through retirement. Concurrent changes fail before
the source is overwritten; inspect them before retrying.

Set `kubernetes.identity_source` when retaining an existing identity ConfigMap name.
Keep the installation name, Helm release and namespace aligned with their existing
owners. Proxy values must contain only the selected identity source.
At execution time the CLI detects the Helm major version. For Helm 4, proxy
upgrades default to client-side apply so that `up` can restore the membership
patched by `down` on the same release. Helm 3 uses its native default. An
explicit `proxy.server_side` setting in a supported configuration takes precedence.
The CLI does not force field ownership.

For an existing Docker native installation, `proxy.native_environment_file` and
`proxy.native_state_directory` select its original protected environment and state.
The CLI verifies project, files, identity scope, actual Docker engine and native
controller ownership before mutation. `proxy-up`, `proxy-down`, `status` and
`logs` use this compatibility path. The owner environment retains the original
native installation identity and state paths.
If the native deployment was captured from a different directory, set
`proxy.native_invocation_directory` to that original application directory.

Custom Compose platform/CE inputs support `project_directory`, ordered `env_files`
and `profiles`. Choose either `env_file` or `env_files`. Use `platform.services`
for an exact service list when a Compose model includes application services.
These scopes are bound into the installation receipt. A custom CE can set
`readiness_via_compose: true` to probe its selected `service` with `wget` at
`http://127.0.0.1:18000/readyz` inside the container before association.
For a CE already deployed by a Kubernetes application chart, custom CE settings
can select `namespace`, `release` and exact `workloads` (Deployment or StatefulSet).
`ce-up` verifies their live Helm ownership, scales only those workloads to one and
waits for rollout. It does not change application templates or create MAS identities.
Owners can prepare CE policy and shared configuration with `ce.patches`, an ordered
list of exact `resource` and JSON Patch `file` inputs. Patches must start with UID
and resourceVersion tests and change only individual ConfigMap data fields or pod
template fields. Optional `create_file` supplies a Helm-owned ConfigMap when it
does not yet exist; creation refuses a concurrent name collision. The CLI verifies
every selected resource before mutation and then applies patches conditionally.
File paths and resources are pinned in the receipt; contents may change between
explicit runs. A failure stops before CE scaling; inspect the conflict and regenerate
inputs before retrying. Multi-resource updates are not an atomic transaction.

For ordered Compose initialization, `platform.stages` supplies `action` and
`services` for each step. Supported actions are `up`, `run` (one ephemeral job)
and `restart`; only `up` accepts `wait: true`. A `run` stage can set
`container_name` to give its ephemeral job an exact Docker name from creation.
An existing container with that name causes Docker to refuse the job; the CLI
does not remove it. Each selected service must also
appear in `platform.services`. `platform-restart` restarts the subset declared in
`platform.restart_services` and verifies platform readiness. It requires an
existing installation receipt.

Kubernetes owners can apply successive phases of their own chart with
`apply-platform`. Set `platform.chart`, `values_files`, `release` and `namespace`;
`mutable_values: true` allows content changes at the same owned values paths.
The CLI snapshots the values before Helm runs and records the applied revision.
The result has `phase: Applied` and `readiness_pending: true`: the application
owner must verify each phase before continuing. This action deliberately does
not wait for workloads that the owner has not activated yet. Optional
`server_side: false` selects client-side apply with Helm 4.

A Kubernetes owner managing a local management port-forward can set
`platform.management_origin` to
`kubernetes:CONTEXT/namespace:NAMESPACE/service:SERVICE:PORT`. The context and
namespace must match the selected Kubernetes context and platform namespace, and
`management_url` must address the local forward. The owner creates and maintains
the forward to that service. Registration receipts use this stable origin across
local forwarding port changes.

Registration writes JSON when `mas.identity_file` ends in `.json`, and YAML
otherwise. Repeated registration preserves matching existing artifact bytes.
CE association verifies the exact registered agent, provider and MCP membership
before writing the association.

Known native network overlaps, exhausted address pools, occupied ports and Compose
ownership conflicts have distinct error codes and recovery guidance. HTTP 409
management conflicts retain a specific diagnostic. Error messages omit captured
native output and management response bodies that could contain credentials.

For `bind_source_unavailable`, preserve generated inputs and registration receipts.
Check the selected Docker context, the configured source files and Docker Desktop
file sharing. A file readable by the CLI can still be unavailable to the daemon;
its existence does not establish a file-sharing race or justify deleting state.

An existing default network with empty Compose labels is an ownership conflict,
distinct from address-pool exhaustion. Inspect that exact network and its attached
containers. Reuse it as `external: true` only after the owner has verified that
sharing is intended; this makes network creation the external owner's responsibility.
Do not prune or recreate a shared network to bypass the ownership check.

## Python API and JSON

```python
from ioc_proxy_cli import Setup

setup = Setup('/absolute/path/setup.yaml')
preview = setup.plan('up')
diagnostics = setup.doctor()
compatibility = setup.compatibility()  # Kubernetes: input_files=['rendered-workloads.yaml']
result = setup.up()
```

For commands that return normally, `--json` emits one stdout object:
`{"ok": true, "data": ...}` or
`{"ok": false, "error": {"code": "...", "message": "..."}}`. Failures return a
nonzero status. The offline doctor reports readiness in the response. A failed Python `doctor --live` check exits 2 with the report.
`--help` and `--version` produce plain text even with `--json`; Ctrl+C returns 130
without an envelope. Native command errors omit captured output and credentials.
Port forwarding runs in the foreground; its completion envelope is emitted when
the process exits. Ctrl+C terminates that operation.

## Development and provenance

Run from the monorepo root:

```sh
make cli-check
make cli-build
```

The root CI owns package and installed-wheel checks. The build derives the
package version from the scoped `ioc-proxy-cli-v*` Git tags. The release workflow
passes the version selected by Python Semantic Release directly to the build.

[Resource provenance](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/src/ioc_proxy_cli/assets/provenance.json) records exact
upstream revisions, checksums and package adaptations. Proxy resources track
native main `ebc0fdd2d6e6809441d42dd265874c1fac314d0e`, including CFN-only audit and
both adapters. CF/SCOPE assets retain their recorded source lineage. Refresh
assets deliberately and rerun packaging/rendering checks. Offline tests establish
packaging and orchestration behavior; live image, cluster and enforcement
qualification remains separate.

## Documentation development

The local [Zensical](https://zensical.org/) site uses the IoC palette and text-only
identity. Documentation tooling requires Python 3.11+:

```sh
cli/.venv/bin/python -m pip install -e './cli[docs]'
make cli-docs
make cli-docs-serve
```

`scripts/docs_content.py` generates guides from this README and CLI reference
from the parser. Edit those sources, not generated files in `docs/guide/` and
`docs/reference/`. Homepage, troubleshooting and theme assets live in `docs/`;
navigation lives in `zensical.toml`. The repository override in `overrides/`
avoids anonymous requests for private repository statistics. Regenerate after
source changes. Documentation builds locally; no publication workflow is enabled.
