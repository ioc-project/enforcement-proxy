<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC Enforcement Proxy

IoC Enforcement Proxy applies Cognition Fabric decisions to configured interactions in
multi-agent systems (MAS). It holds an interaction, asks CF for a `Disposition`, applies
allow/block and sends audit evidence to CFN. CF owns policy, context and Cognition Engine
(CE) orchestration.

The [Cognition Fabric monorepo](https://github.com/ioc-project/cognition-fabric) owns the
management plane, CFN runtime, CE/enforcement contracts and shared deployment assets
under `deploy/`. [SCOPE](https://github.com/ioc-project/scope) supplies observability
and session context. The [standalone demos](demos/README.md) use external
CF endpoints. Only the private Docker qualification fixtures need the CF
source checkout with the [SCOPE integration](https://github.com/ioc-project/cognition-fabric/pull/139). See the
[dependency guide](docs/dependencies.md#scope-cognition-fabric-integration) for image
defaults, configuration and migration steps.

| Folder | Purpose |
| --- | --- |
| [backend/](backend/README.md) | Shared Go mediation core, Envoy/OpenShell adapters, installation controllers and CF clients |
| [cli/](cli/README.md) | Generic `ioc-proxy-cli` setup CLI, Python API and bundled deployment resources |
| [deployments/](deployments/README.md) | Container images, native Compose runtime and Kubernetes Helm chart |
| [wasm/](wasm/README.md) | Envoy Proxy-Wasm traceparent extension |
| [demos/](demos/README.md) | Portable NOA and Example MAS applications with v2 onboarding |
| [qualification/](qualification/README.md) | Isolated integration fixtures and dated validation evidence |
| [tests/](tests/README.md) | Python tooling and deployment tests |
| [scripts/](scripts/README.md) | Development, CI, integration and documentation tooling |
| [docs/](docs/README.md) | Architecture, specifications, decisions and project guidance |
| [portal/](portal/README.md) | Public documentation portal published to GitHub Pages |

## Get started

Start with an instrumented MAS and a running Cognition Fabric (CF). If you
need a platform, follow the [CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/).
The CLI connects to CF and leaves CF, CFN, SCOPE, CE and workspace setup to the
platform owner.

## Setup CLI

Install on Linux or macOS with Python 3.10 or newer. If you previously used a
managed installation with CLI 0.9.0, [plan the handover](cli/README.md#migrating-an-older-installation)
before upgrading.

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install --upgrade ioc-proxy-cli
```

For the version in this checkout, use `python3 -m pip install ./cli` in the
virtual environment. Check `ioc-proxy-cli --version` before starting.

### Start a Compose demo with one v2 file

From the repository root, prepare the [demo environment](demos/README.md#single-file-onboarding)
and check the CFN and CE settings in your chosen YAML. The following example
uses NOA, Docker Desktop and a local CF with a bound workspace. Set the model
gateway URL and key in `demos/noa/.env` before running it.

```sh
export IOC_CF_MANAGEMENT_URL=http://127.0.0.1:9000
export IOC_CF_ENFORCEMENT_ADDRESS=host.docker.internal:9003
ioc-proxy-cli doctor -f demos/noa/ioc.yaml
ioc-proxy-cli compatibility -f demos/noa/ioc.yaml
ioc-proxy-cli plan -f demos/noa/ioc.yaml
ioc-proxy-cli up -f demos/noa/ioc.yaml
ioc-proxy-cli status -f demos/noa/ioc.yaml
```

Use `demos/example-mas/ioc.yaml` for the two-agent demo without a model.
[Send a request and check the CF audit](demos/README.md#single-file-onboarding)
before retiring NOA with `ioc-proxy-cli down -f demos/noa/ioc.yaml`.
Keep the installation state for the next run.

### Onboard your application

- For an existing MAS, supply [canonical IDs](cli/examples/ioc.yaml) and
  the enforcement address. New registration also needs management access and
  a default workspace bound to the chosen CFN.
- For Plain Python, LangChain and LangGraph in one process, follow the
  [Python quickstart](portal/docs/quickstart/python.md).
- For Compose or existing Kubernetes workloads, see the [native guide](cli/README.md#configure-your-mas)
  and [experimental OpenShell requirements](cli/README.md#openshell-with-one-yaml).
- Use `ioc-proxy-cli init` only for the [v1 installer](cli/README.md#native-installation-files).
  An explicit `-f` selects the intended file even when `setup.yaml` also exists.

The [qualification fixtures](qualification/README.md) run separately in isolated
test environments. Build the [CLI documentation](cli/README.md#documentation-development)
locally with `make cli-docs`.

<a id="technical-direction"></a>

## Current implementation

The proxy governs configured agent-to-agent (A2A) requests and Model Context Protocol
(MCP) tool calls. The [two adapters](portal/docs/flavors/index.md) share the Go
mediation core and send activity references, not request bodies, to CF for a decision.

- **Envoy** runs a Go HTTP filter before the router and propagates W3C `traceparent`.
- **OpenShell** uses supervisor middleware to authorize selected HTTP/1.x requests
  from sandboxed applications.

By default, both adapters block the request if CF is unavailable or times out.
CFN stores the audit records. [Audit delivery](docs/specs/audit-persistence-settings.md)
is best effort: queue overflow, permanent rejection and restarts can lose records.

The [demos](demos/README.md) also exercise model requests on configured HTTP routes.
These results apply only to the tested deployments. They do not establish production
readiness or guarantee that all traffic passes through the proxy.
See [traffic coverage](docs/specs/traffic-paths.md) for each adapter's limits.

## Development

Install the shared Python test dependencies, then run the root checks:

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install -r tests/requirements.txt
make build
make test
make docs-beads-check
```

`make build` builds the Go backend. The actual Linux Envoy shared library uses
`make sidecar-build`; the CLI has separate `make cli-check` and `make cli-build` targets.
See [tests](tests/README.md) and [CI availability](scripts/README.md#ci-availability)
for prerequisites, organization fork policy and opt-in live checks. The workflow
requires build and controlled integration gates for all PRs, including forks. Main publishes images and Helm after these
gates pass. The owned images use `ghcr.io/ioc-project/ioc-<component>`; see the
[image catalogue and migration instructions](deployments/images.md#published-repository-migration).
Controlled fixtures do not establish live CF or production qualification.

## Documentation

The [documentation portal](https://ioc-project.github.io/enforcement-proxy/) ([source](portal/README.md))
summarizes the IoC integration and the Sidecar and OpenShell flavors, and links the
canonical CF quickstart to proxy-specific configuration and qualification.
For detail, start with [documentation ownership](docs/README.md), [architecture](docs/architecture.md)
and the [specification index](docs/specs/README.md). The
[ADR index](docs/decisions/README.md) preserves decision history.
[Status](docs/status.md), [actions](docs/actions.md) and [roadmap](docs/roadmap.md)
are generated from the Beads snapshot committed on `main`.

## Contributing

See [contributing](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).
Report security issues privately through [SECURITY.md](SECURITY.md).

## License

Licensed under [Apache-2.0](LICENSE.txt). Component-specific attribution is retained with
vendored dependencies, including the [OpenShell notice](backend/third_party/openshell/NOTICE.md).
