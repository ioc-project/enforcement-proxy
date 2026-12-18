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

- In a virtual environment, run `python -m pip install --upgrade ioc-proxy-cli`
  for CLI 0.10.0 or later, or `python -m pip install ./cli` from the repository root.
  [Migrate a managed installation](../cli/README.md#migrating-an-older-installation)
  before upgrading. After installation only the application directory is required.
- Use Docker Compose v2, Bash and access to the application and
  proxy images. NOA uses the published trip planner image as its base.
- Use an existing CF with its default workspace bound to an online CFN.
  The samples select `demo-cfn` and an online Template CE. Adjust `fabric.cfn_name`,
  `ce.address` (the CE's registered enforcing address) and `ce.readiness_url`
  (reachable from the CLI) for your installation. Omit the `ce` section if your
  platform manages associations. The [CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/)
  covers provisioning. The CLI leaves CF, CFN, SCOPE, CE and workspace bindings
  under the platform owner's control.
- The examples use plaintext CF on an isolated development network. Keep
  credentials in the application's private environment. Use separate projects
  and state for each installation. An existing registered MAS should use
  `mas.mode: existing` with its canonical IDs and no `ce` section. See the
  [CLI guide](../cli/README.md) before enrolling a running deployment.
  Enrollment can recreate selected workloads.

## Single-file onboarding

The Compose demos already include a v2 document. Skip `init`. Choose one
application directory from the repository root and create its private settings
file only if missing.

```sh
cd demos/noa  # or demos/example-mas
test -e .env || cp .env.example .env
```

Edit `.env` before starting the application.
The collector defaults to `http://host.docker.internal:4318`. Override
`OTLP_HTTP_ENDPOINT` if your collector uses a different HTTP origin.
Use a reachable IPv4 address if the Docker host alias resolves to an unreachable
IPv6 address. NOA also needs `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY`.
Use the file so that Compose can still resolve settings after the shell exits.
Keep it private and outside version control.

The supplied documents register a MAS. For an existing MAS, supply canonical
IDs and omit the CE mapping. That path needs only the enforcement endpoint
for CF access. Keep the application settings in `.env`.
The CLI reads the CF endpoint variables from the shell, or you can put explicit
`fabric.management_url` and `fabric.enforcement_address` values in the YAML.
Use `IOC_PROXY_CLI_TOKEN` in the shell if management authentication is required.

For registration against a separately running CF on Docker Desktop, export
these two variables for the CLI.
Management runs from the terminal. Enforcement runs from the proxy.

```sh
export IOC_CF_MANAGEMENT_URL=http://127.0.0.1:9000
export IOC_CF_ENFORCEMENT_ADDRESS=host.docker.internal:9003
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli compatibility -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
```

The default [Example MAS](example-mas/ioc.yaml) and [NOA](noa/ioc.yaml)
configurations opt into building the application image before registration.
The controller injects identities and mediates application traffic. The only
published HTTP port belongs to the local ingress. Send a request to the selected app.

```sh
# Example MAS
curl -fsS http://127.0.0.1:18100/ask -H 'Content-Type: application/json' \
  -d '{"question":"Hello"}'

# NOA
curl -fsS http://127.0.0.1:18830/ask -H 'Content-Type: application/json' \
  -d '{"question":"Plan a trip from Celestia to Luminos.","thread_id":"trip-1","debugging":false}'
```

Check CF decisions for this MAS. A successful HTTP response alone does not prove
that every call was mediated. Run `ioc-proxy-cli down -f ioc.yaml` to retire the installation
and stop its managed ingress. Keep `.ioc-proxy-cli/` for safe reuse. The CLI leaves
CF registrations, application data and unrelated services in place.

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

On Kubernetes, match the namespace and Deployment names to your MAS. Set
`IOC_CF_ENFORCEMENT_ADDRESS` to a cluster-reachable endpoint. Configure trust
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

OpenShell is experimental. Complete the [trust prerequisites](../cli/README.md#openshell-with-one-yaml)
before enabling the Kubernetes evidence flags. Keep the OTLP collector on a
different host from the model provider and verify both are reachable from the
sandbox. For Compose builds, keep the explicit image tags in the examples.
Both Compose examples request a loopback-only host binding.
For fault injection, a separate test platform or historical campaigns see
[qualification](../qualification/README.md).
