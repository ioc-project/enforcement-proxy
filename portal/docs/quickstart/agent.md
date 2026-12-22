<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Onboard your MAS

Add **one Envoy gateway** to an existing Docker Compose multi-agent system
(MAS). You keep your application and your running Cognition Fabric (CF).
You add one file, `ioc.yaml`, then test that a blocked call never reaches
the receiving agent.

| Where do your agents run? | Start here |
|---|---|
| Separate Compose services | Follow this walkthrough. |
| One Python process, including LangChain or LangGraph | Use the [cooperative Python gateway](python.md). Only explicitly wrapped [internal calls](python.md#advanced) can be checked. |
| OpenShell sandboxes or Kubernetes Deployments | See [other deployments](#other-deployments). |
| No working CF yet | Start with [CF and NOA](noa.md). |

## One-file onboarding

This guide uses **CLI 0.10.0 or later** with a version 2 onboarding file.
The CLI connects to an external CF. It does not deploy CF, SCOPE or a
Cognition Engine (CE). If an older CLI managed those services, follow the
[migration guide](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#migrating-an-older-installation)
**before upgrading**.

Already using `setup.yaml` with external CF? Keep the [v1 workflow](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#use-the-v1-installer)
for that installation. For v2, skip `init` and specify `-f ioc.yaml` explicitly.
Otherwise `setup.yaml` takes precedence.

**Before:** the `travel` Compose project has three Python agents and one MCP
server. The planner delegates to flights and hotels. Both specialists use tools.

```mermaid
flowchart LR
    P[Planner] -->|A2A| F[Flights]
    P -->|A2A| H[Hotels]
    F -->|MCP| T[Tools]
    H -->|MCP| T
```

**After:** every arrow above goes through the same gateway. Here is one
call from the planner to flights:

```mermaid
flowchart LR
    P[Planner] -->|mTLS| E[Envoy]
    E <-->|GetDisposition| C[CF node]
    E -->|If allowed| F[Flights]
```

The Go filter in Envoy holds the request and sends CF the MAS, source,
destination and activity references, not the request body. CF consults
the CE. On a block, Envoy replies to the planner
without contacting flights.

<a id="prerequisites"></a>

## 1. Check prerequisites

- **CF owner:** provide a CF node (CFN) enforcement address reachable **from
  Envoy**, its TLS trust requirements, and an online CE. Confirm the default
  workspace is bound to that node. For an existing registration, the CE must
  already be associated with your MAS.
- **Agent instrumentation:** instrument every agent that makes a governed
  call with the Observe SDK or equivalent instrumentation. Verify that
  [SCOPE](https://ioc-project.github.io/scope/) has the evidence the CE needs
  for that call **before the CE decides**. Exporting a trace only after the
  call finishes is too late. The proxy sends CF the trace and span IDs, not
  the evidence itself.
- **Application owner:** start from a trusted Compose directory with working
  service healthchecks. Keep the original files and images for rollback.
  Use Linux images with private PID namespaces, `/proc`, `/bin/sh`, `/bin/sleep`
  and `/bin/readlink`.
- **Docker host:** use Docker Engine 28+ with isolated bridge support, recent
  Compose with `config --no-env-resolution` and replacement tags, and access
  to the [runtime images](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/images.md).
  Check [network and ingress requirements](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/adapter-setup.md#agent-bypass-boundary)
  before enrolling an app with custom networks, mounts or a separate ingress.

Use one Compose service per agent or MCP server. The examples below assume
prebuilt images and an application-owned entry point. For runnable applications
with their own ingress, see [Example MAS and NOA](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md).

<a id="application-environment"></a>

## 2. Declare calls in Compose

In your existing `compose.yaml`, merge these settings into each **caller**.
Keep your images, commands, healthchecks and other environment variables.
The `tools` service already exists in this project. Replace the service
names and ports with yours.

```yaml
services:
  planner:
    environment:
      A2A_HTTP_URLS: '{"flights":"http://flights:8082","hotels":"http://hotels:8082"}'
  flights:
    environment:
      MCP_SERVER_URL: http://tools:3000/mcp
  hotels:
    environment:
      MCP_SERVER_URL: http://tools:3000/mcp
```

The CLI reads a single Compose file at `runtime.file`. Check its service
names with your actual Compose project name:

```sh
docker compose -p travel -f compose.yaml config --services
```

Expect `planner`, `flights`, `hotels` and `tools`. Use exact service names
as local hosts. Keep credentials, query strings and fragments out of URLs.

The controller reads these settings, generates routes and rewrites the URLs
inside the enrolled containers. **Your clients must read the rewritten
values at startup**, including any path prefix. Hardcoded destinations
will not work. No hand-written Envoy configuration is needed.

| Call | Client behavior | Activity reference |
|---|---|---|
| A2A | Append `/message:send` or `/message:stream` to the selected `A2A_HTTP_URLS` base. | `message.metadata.observe.traceparent` (REST) or `params.metadata.observe.traceparent` (supported JSON-RPC). |
| MCP | Use `MCP_SERVER_URL` for `tools/call`. Honor `MCP_CONTROL_URL` if routing controls separately. | `params._meta.traceparent` |
| Optional model call | Append `/chat/completions` to `AI_GATEWAY_BASE_URL` or `OPENAI_BASE_URL`. Map the provider in `providers`. | HTTP `traceparent` header |

Use the same trace and span IDs as the [activity published to SCOPE](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/tracing-contract.md#application-scope-evidence-path).
An HTTP header alone does not replace A2A or MCP metadata. If exporting
over OTLP HTTP, check the supported `OTLP_HTTP_ENDPOINT` route before enrollment.

### Use the generated client certificate

The controller mounts a CA, client certificate and private key for each
caller. **Do not create them or put them in Compose.** If your clients
already honor all three variables, skip this change. Otherwise, adapt the
HTTP client used by the A2A and MCP transports. For example, in the enrolled
planner's [HTTPX client](https://www.python-httpx.org/advanced/ssl/):

```python
import json
import os
import ssl

import httpx


def send_to_flights(payload):
    base = json.loads(os.environ["A2A_HTTP_URLS"])["flights"]
    tls = ssl.create_default_context(cafile=os.environ["HTTP_CA_FILE"])
    tls.load_cert_chain(os.environ["HTTP_CERT_FILE"], os.environ["HTTP_KEY_FILE"])
    with httpx.Client(verify=tls, trust_env=False) as client:
        return client.post(base.rstrip("/") + "/message:send", json=payload)
```

Here `payload` is your existing instrumented A2A request. In a long-running
agent, configure its client once and reuse it. Keep this certificate scoped
to Envoy. Never retry a failed call directly against the original URL.
If you changed client code, rebuild the affected application images before
enrollment.

<a id="install-the-cli"></a>

## 3. Install and connect

Install the [CLI](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md)
with Python 3.10+ on Linux or macOS. Run the following in the application
directory. Replace the example address with the CFN host and port reachable
**from the gateway**, not a Management URL.

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install --upgrade 'ioc-proxy-cli>=0.10.0'
ioc-proxy-cli --version
export IOC_CF_ENFORCEMENT_ADDRESS=cfn.example.internal:9003
```

CFN connections use TLS by default. This is separate from the client
certificates the controller creates for agents. The example assumes a CFN
certificate trusted by the gateway. If you need private trust or CFN mTLS,
review [adapter trust requirements](../integration.md#connecting-to-cfn);
the native Compose v2 `proxy.environment` does not accept arbitrary TLS file
settings. Keep secrets out of YAML and version control.

<a id="proxy-configuration"></a>

## 4. Create ioc.yaml

An application can be running without being registered in CF. Pick **one**
tab and save its complete example beside `compose.yaml`. Use the actual
Compose project for `runtime.project`. Keep `name` stable: it identifies the
local installation.

=== "Already registered"

    Ask the CF owner for your MAS and member IDs, or look up your MAS
    under **Multi-Agentic Systems** in CF Management. Replace every
    `REPLACE_...` value. Use the MAS `id`, each `agents[].agent_id` and
    the MCP server's `mcp_servers[].id`, not the display names.

    ```yaml
    version: 2
    name: travel
    runtime: {type: docker-compose, project: travel, file: compose.yaml}
    proxy: {adapter: envoy}
    mas: {mode: existing, id: REPLACE_MAS_ID}
    agents:
      - {service: planner, id: REPLACE_PLANNER_ID}
      - {service: flights, id: REPLACE_FLIGHTS_ID}
      - {service: hotels, id: REPLACE_HOTELS_ID}
    mcp_servers:
      - {service: tools, id: REPLACE_TOOLS_ID}
    ```

    No Management URL or token is needed for enrollment. The CLI does not
    verify membership with CF or change CE associations. Confirm those
    with the CF owner before continuing.

    If you added a model call, add a top-level `providers` list with an
    entry such as `{setting: OPENAI_BASE_URL, id: REPLACE_PROVIDER_ID}`.
    Use the provider's registered identity, not the caller's ID or a model name.

=== "New registration"

    Use only if you have permission to create a MAS. Set the Management API
    origin reachable **from the CLI**. Supply `IOC_PROXY_CLI_TOKEN` through
    your secret manager if authentication is required.

    ```sh
    export IOC_CF_MANAGEMENT_URL=https://management.example.internal
    ```

    Replace `travel-cfn` with the online node bound to **Default Workspace**
    (or use `fabric.cfn_id` instead of `cfn_name`). The MCP URL must match
    the service URL in Compose.

    ```yaml
    version: 2
    name: travel
    runtime: {type: docker-compose, project: travel, file: compose.yaml}
    proxy: {adapter: envoy}
    fabric: {cfn_name: travel-cfn}
    ce:
      address: engine.example.internal:50051
      readiness_url: https://engine.example.internal/healthz
    mas: {mode: register}
    agents:
      - {service: planner, name: Planner}
      - {service: flights, name: Flights}
      - {service: hotels, name: Hotels}
    mcp_servers:
      - service: tools
        name: Tools
        transport: streamable-http
        config: {url: "http://tools:3000/mcp"}
    ```

    Use the CE's **registered enforcing address** and a health URL reachable
    from the CLI. Omit `ce` if the platform manages associations. For a
    model provider, add `providers: [{name: Model, setting: OPENAI_BASE_URL}]`.

    On `up`, the CLI registers the MAS and associates the selected existing
    CE. It does not install CF or start an engine. Keep the receipt for retries.

**What you do not need to write:** `setup.yaml`, `identities.yaml`,
`runtime.env`, certificates or Envoy routes. The CLI prepares private inputs
in `.ioc-proxy-cli/travel/` during deployment. The controller generates
routes and credentials. Keep that directory private and preserve it for
updates and removal.

If the application builds from source, set `runtime.build: true` to build
before registration. Only add `runtime.ingress: {planner: ingress}` for a
separate, dedicated Compose service the CLI may start and stop. Do not
adopt an already running ingress this way. See the [Compose example](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/example-mas/ioc.yaml).

<a id="start-and-check"></a>

## 5. Preview and deploy

These commands check local inputs without starting containers or changing CF:

```sh
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli compatibility -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
```

- **Doctor:** expect `"ready": true`. This does not check live connectivity.
- **Compatibility:** expect four coverage entries: two A2A connections from
  `planner` and one MCP connection from each specialist. Fix any `blocked`
  findings. `needs-verification` means you still need to test real traffic.
- **Plan:** existing IDs should show only proxy preparation and startup for
  this example. New registration should also show `register` and, if `ce` is
  present, `associate-ce`. Stop if the plan would create a MAS you already own.

!!! warning "Plan for a restart"
    The controller can recreate enrolled containers to install isolation,
    routes and credentials. Drain traffic before applying the plan. Keep
    application settings needed by Compose in a protected application
    `.env` so they remain available after your shell exits.

```sh
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
ioc-proxy-cli logs -f ioc.yaml --component proxy --tail 100
```

## 6. Prove a block

In a test environment, agree on an **allow** and a **block** with the CE owner.
For example, test the same `planner → flights` route under two known CE
decisions. An always-allow engine cannot demonstrate a block.

1. Record the current number of A2A executions at `flights`. Use its handler
   logs or a counter, not Envoy access logs. Disable retries for this test.
2. With the allow policy, ask the planner to find a flight. With the block
   policy, repeat the request using a fresh trace. Use the application's
   normal entry point so its instrumentation runs.
3. In **CF Management → Audit Trail**, find each trace ID and check the
   source, destination, CF decision and applied outcome for that call.

| CF decision | Planner sees on the A2A call | New executions at `flights` |
|---|---|---|
| Allow | The specialist's response | 1 |
| Block | HTTP 403 from Envoy | 0 |

A 403 alone is not proof: a CF timeout also fails closed. If the decision
is missing, check the CF connection, identity mapping and activity reference.
Audit delivery is asynchronous and best effort. Without matching evidence,
the result is inconclusive.

Repeat for `flights → tools` using a real `tools/call` and count tool executions.
MCP initialization and `tools/list` are not business calls. Restore the
original CE policy after testing.

## 7. Remove enforcement

Drain traffic. Use the same Docker engine, directory, environment and
`ioc.yaml` as for enrollment.

```sh
ioc-proxy-cli down -f ioc.yaml --dry-run
ioc-proxy-cli down -f ioc.yaml
```

Wait for successful retirement. The CLI stops ingress it managed, if any.
It leaves CF, the MAS registration, application data and unrelated services
in place. SCOPE and the CE also keep running. Preserve `.ioc-proxy-cli/`
for re-enrollment or recovery.

**Retirement does not restore your previous deployment.** To resume
without enforcement, restore your original application files, client
configuration and images first. Then start your original project, for example:

```sh
docker compose -p travel -f compose.yaml up -d
```

## Other deployments

### OpenShell Docker additions

Start from your `ioc.yaml` in step 4. Replace **only the `proxy` block** with
the one in the [OpenShell Compose example](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/openshell-compose.yaml).
Keep all three agents (`planner`, `flights`, `hotels`) and the `tools` MCP server.
The example omits both specialists, so copying the whole file leaves both
A2A destinations unmapped.

Use one service per identity and one replica per MCP server. Remove
`runtime.ingress` if you added it for Envoy. The controller replaces
selected containers with native sandboxes.
The supervisor checks selected HTTP/1.x calls through middleware; skip the
Envoy client certificate example.

Before `up`, provision an authenticated gateway on the same Docker daemon
and register the middleware. Export the six `OPENSHELL_*` variables
referenced by `proxy.environment` in the example, including the protected
trust directories. The CLI does not create gateway trust. Check the
[OpenShell prerequisites](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#openshell-with-one-yaml)
and use the same commands as above. Retire the existing installation before
changing adapters.

### Kubernetes

Start with existing Deployments and Services. In the step 4 `ioc.yaml`,
**replace the entire `runtime` block**. Remove the Compose fields `file`,
`project`, `build` and `ingress`. Use your context, namespace and rendered
workload files for offline checks:

```yaml
runtime:
  type: kubernetes
  context: example-context
  namespace: travel
  manifests: [workloads.yaml]
```

Keep all members. In `agents` and `mcp_servers`, replace each `service` key
with `deployment` and use the actual Deployment name. The application owner
manages the Deployments. Choose the `proxy` block for your adapter:

- [Envoy profile](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/example-mas/ioc.kubernetes.yaml):
  one Istio proxy per enrolled Pod. Supply administrator-qualified Helm
  values through `proxy.values_file`. The [node guard and Istio prerequisites](../flavors/sidecar.md#install-on-kubernetes)
  must be ready before enrollment. Use dedicated ServiceAccounts and the
  [MCP ingress guard](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#other-targets)
  for the example MCP server.
- [OpenShell profile](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/openshell-kubernetes.yaml):
  install Agent Sandbox and verify containerd Strict supplemental groups and
  NetworkPolicy enforcement before enabling the qualification flags.
  Use stateless, single-container Linux Deployments with an explicit command
  and an `exec` readiness probe. Pin workload, client and middleware images
  by digest. Docker gateway credentials are not used in this profile.

After `up`, check `status` for active bindings before testing. Keep the
same installation name and release when repeating `up` after `down`.
