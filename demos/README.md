<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Add enforcement to an instrumented MAS

Choose [Example MAS](example-mas/) for two agents and an MCP tool, or
[NOA](noa/) for a moderator, three specialists, MCP and a model gateway.
Each directory can be copied outside this checkout. The application owns its
Compose file, image and settings. The CLI reads one v2 onboarding document per run.

## Prerequisites

- Install the CLI from this revision with `python -m pip install ./cli` in an
  active virtual environment. After installation only the application directory
  is required. Use Docker Compose v2, Bash and access to the application and
  proxy images. NOA uses the published trip planner image as its base.
- The Compose examples start a local development stack on Docker Desktop.
  Allow access to the CF, SCOPE and Template CE images and enable amd64
  emulation on ARM hosts. Run one local stack at a time. Reserve ports
  9000–9003, 8081–8082, 4317–4318, 5456, 5672, 15672, 7474, 7687, 8123 and 9009.
  Use [external CF](#use-an-existing-cf) for a shared installation.

## Single-file onboarding

Run these commands in the chosen application directory. Skip `init` for
the supplied v2 files. Example MAS needs no
environment file. For NOA, copy `.env.example` to a private `.env` if needed.
Set `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY` for your model provider.
Requests may incur provider charges. Both apps default to the local collector
at `http://host.docker.internal:4318`. Override `OTLP_HTTP_ENDPOINT` for a
different collector. Use the Docker operator from this revision for IPv4
resolution of the host alias. With an older operator on a dual-stack host,
set `OTLP_HTTP_ENDPOINT` to the Docker host's reachable IPv4 HTTP origin
on port 4318 if the collector returns 503 through Envoy.

```sh
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
```

The supplied `platform: {mode: managed}` starts CF, its UI, a CFN and SCOPE.
The CLI waits for readiness, binds the default workspace, registers the MAS,
starts and associates the Template CE, then enables enforcement. The samples
explicitly select `decision: allow`. This development CE permits all calls
and the local CFN uses plaintext. Use an isolated environment. The UI is at
<http://localhost:9001>. The CLI generates the administrator password
(`ADMIN_USER_PASSWORD`) in `.ioc-proxy-cli/<name>/platform.env`. Keep the
entire directory private and preserve it for restarts.

The default [Example MAS](example-mas/ioc.yaml) and [NOA](noa/ioc.yaml)
configurations opt into building the application image before registration.
The controller injects identities and mediates application traffic. The Envoy profiles expose one
application ingress on loopback. Send a request to the selected app.

```sh
# Example MAS
curl -fsS http://127.0.0.1:18100/ask -H 'Content-Type: application/json' \
  -d '{"question":"Hello"}'

# NOA
curl -fsS http://127.0.0.1:18830/ask -H 'Content-Type: application/json' \
  -d '{"question":"Plan a trip from Celestia to Luminos.","thread_id":"trip-1","debugging":false}'
```

## Verify enforcement

From the application directory (`demos/example-mas` or `demos/noa`), select
the installation name from `ioc.yaml`.
For the bundled stack, inspect the registered MAS ID, recent CFN records
and SCOPE sessions. Use your platform's authorized endpoints for external CF.

```sh
name=example-mas  # Use noa for the trip planner
cat ".ioc-proxy-cli/$name/mas-id"
curl -fsS 'http://127.0.0.1:9002/api/internal/mgmt/audit?resource_type=ENFORCEMENT_PROXY&page=0&pageSize=100'
curl -fsS 'http://127.0.0.1:8081/api/v1/sessions/?limit=10'
```

Match the response's `session_id` in SCOPE. In CFN audit, check the MAS ID,
source, destination and returned disposition for the request. Look for A2A
and MCP decisions in Example MAS. NOA also calls its model provider. The
number of calls can vary. A successful HTTP response alone cannot confirm
enforcement.

For a managed Example MAS block test, set `ce.decision` to `deny`, run
`ioc-proxy-cli up -f ioc.yaml` again and repeat the request. Check for
HTTP 403 and a blocked A2A call in CFN audit with no upstream invocation.
Restore `allow` and repeat `up` to re-enable calls.

## Stop a managed stack

```sh
ioc-proxy-cli down -f ioc.yaml
ioc-proxy-cli platform-stop -f ioc.yaml
```

`down` retires enforcement and stops the managed ingress and CE.
`platform-stop` stops the managed CF/SCOPE services. Registrations, volumes
and local state are retained. Use the same directory and `up` to restart.

## Use an existing CF

Before the first run, replace **both** the managed `platform` and `ce` entries
in the chosen Compose example with the following settings. Use your actual
online CFN. The default workspace must already be
bound to that CFN. The example uses an existing Template CE. Set
`ce.address` to the exact enforcing address registered with the selected CFN. Omit `ce` if the platform handles associations.

```yaml
platform: {mode: external}
fabric: {cfn_name: demo-cfn}
ce:
  address: ioc-scale-cf-deploy-template-ce:50051
  readiness_url: http://127.0.0.1:8082/healthz
```

```sh
export IOC_CF_MANAGEMENT_URL=http://127.0.0.1:9000
export IOC_CF_ENFORCEMENT_ADDRESS=host.docker.internal:9003
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
# Send a request and inspect the decision before retirement.
ioc-proxy-cli down -f ioc.yaml
```

Management and CE readiness must be reachable from the CLI. The proxy must
reach the enforcement endpoint. Set `IOC_PROXY_CLI_TOKEN` when required.
Remove the plaintext override for a TLS CFN. External mode leaves the CF,
SCOPE and CE running. It remains the default if `platform` is omitted.
For an existing installation keep its original YAML, name, endpoints and
state. Use a distinct directory and project name to try another mode.
Kubernetes profiles continue to require external CF.

## Use your own MAS

Keep your application code, Compose file and images. Start from the
[existing-identity example](../cli/examples/ioc.yaml) when CF already knows the MAS.
Match `runtime.file`, `runtime.project` and the service names to the actual
deployment. Supply canonical IDs for the MAS, agents, MCP servers and any
external destinations. Omit `runtime.build` for prebuilt images. Only declare
`runtime.ingress` for a new ingress service that the installation may manage.
For application-owned ingress, review the trusted peer settings in the
[adapter contract](../docs/specs/adapter-setup.md).

Use `ioc-proxy-cli compatibility` and `ioc-proxy-cli plan` before `up`.
Schedule a maintenance window for running workloads. The controller can
recreate services while applying enforcement. Retirement does not restore
an earlier application deployment.

## Other targets

For an isolated development environment, see [automatic gateway and Minikube
preparation](../qualification/README.md#portable-applications-on-docker-desktop).
The helper keeps cluster administration and private signing keys outside the
application onboarding file.

Pass the same `-f` file to each command. Choose one profile per directory.
When both default names exist, `setup.yaml` takes precedence over `ioc.yaml`.

| Target | File | Application and administrator prerequisites |
| --- | --- | --- |
| Compose with Envoy | `ioc.yaml` | Local application sources, Docker and settings above |
| Compose with OpenShell | `ioc.openshell.yaml` | Authenticated gateway, trusted middleware, sandbox-reachable endpoints and the six `OPENSHELL_*` inputs listed in the file |
| Kubernetes with Envoy | `ioc.kubernetes.yaml` | Existing Deployments and Services, `IOC_KUBE_CONTEXT` and `IOC_PROXY_VALUES_FILE` pointing to administrator-qualified values including the node guard and signed release |
| Kubernetes with OpenShell | `ioc.kubernetes.openshell.yaml` | Existing supported Deployments, `IOC_KUBE_CONTEXT`, digest-pinned client and middleware, Agent Sandbox and qualified CNI |

On Kubernetes, match the namespace and Deployment names to your MAS.
Set `IOC_CF_MANAGEMENT_URL` for CLI registration and
`IOC_CF_ENFORCEMENT_ADDRESS` for the proxy in the cluster. Select the bound
CFN and an online CE as described under [external CF](#use-an-existing-cf). Configure trust
and runtime settings for your cluster. The application owner installs the MAS
and controls its lifecycle. Supply `runtime.manifests` for offline compatibility
checks against rendered workloads. See [operator requirements](../deployments/helm/ioc-enforcement-proxy/operator.md).

For the Kubernetes Envoy profiles, use a loopback MCP server on
`127.0.0.1:8001` with the qualified MCP ingress guard on port `8002`.
The Service exposes `8001` with `targetPort: 8002`. Configure the Example MAS
worker with `MCP_SERVER_URL=http://mcp:8001/mcp`. Its Compose and OpenShell
profiles use port `8000`.

Use a dedicated ServiceAccount per workload. In the isolated test cluster,
we used `Recreate` to avoid overlapping generations, HTTP readiness probes on
`/ready` for the agents and a process-owned listener check for the loopback
MCP server. The node guard can block a probe that opens a local connection
from an application container.

Send requests through the application's ingress. If the coordinator or moderator
accepts a public `POST /ask`, declare that exact endpoint using the
`ioc.cisco.com/public-ingress` pod template annotation and restrict access at
the ingress. For Envoy workloads with outbound routes, the operator checks
the mounted identity in every proxy before reporting `Active`. Once `up`
completes, send a test request and confirm the corresponding CE decisions.

On native Kubernetes, `proxy.timeout` sets the wait in seconds for each Helm
upgrade, activation or retirement. The defaults are 300 for Envoy and 600 for
OpenShell. If a wait expires, check `ioc-proxy-cli status` and the binding
conditions before retrying. Keep the same installation name and release when
starting again after `down`.

For NOA on OpenShell, supply an HTTP model endpoint on a host distinct
from the collector. If your provider uses HTTPS, use an authenticated
application-owned forwarder that verifies its certificate. See the
[OpenShell prerequisites](../qualification/README.md#openshell-on-compose).

OpenShell is experimental. Complete the [trust prerequisites](../cli/README.md#openshell-with-one-yaml)
before enabling the Kubernetes evidence flags. Keep the OTLP collector on a
different host from the model provider and verify both are reachable from the
sandbox. For Compose builds, keep the explicit image tags in the examples.
Both Compose examples request a loopback-only host binding.
For fault injection, a separate test platform or historical campaigns see
[qualification](../qualification/README.md).
