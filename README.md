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
and session context. Docker demos require a CF checkout with the
[SCOPE integration](https://github.com/ioc-project/cognition-fabric/pull/139).
The CLI bundles the corresponding deployment configuration. See the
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

For a first end-to-end run, follow the
[Cognition Fabric quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/).
It owns CF/SCOPE startup, NOA onboarding and the audit UI walkthrough, and already
uses the Envoy enforcement runtime. No proxy checkout is required for that sample.

Then [continue with proxy configuration and qualification](portal/docs/quickstart/noa.md).
For an existing fabric, use the [standalone applications](demos/README.md).
From either application directory run `ioc-proxy-cli up` after configuring the
application and fabric endpoints. The [qualification harness](qualification/README.md)
is reserved for isolated integration tests.

## Setup CLI

For an instrumented Python application, follow the
[one-file quickstart](portal/docs/quickstart/python.md). It covers Plain Python,
LangChain and LangGraph in one process, Docker Compose and Kubernetes.
For OpenShell, follow the [native one-file guide](cli/README.md#openshell-with-one-yaml).
For the v1 installer, continue below.

Install the CLI with Python 3.10 or newer on Linux or macOS.
[**ioc-proxy-cli on PyPI**](https://pypi.org/project/ioc-proxy-cli/)

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install ioc-proxy-cli
ioc-proxy-cli init
```

To install from this checkout, run:

```sh
make cli-install
cli/.venv/bin/ioc-proxy-cli init
```

Supply your MAS's native Compose files or existing Kubernetes workloads, endpoint
configuration and existing identities or registration inputs. Choose Envoy or
OpenShell, connect to an existing CF analytics platform or provision one, and optionally manage
a CE. Run `doctor`, `compatibility` and `plan` before `up`. The
[compatibility check](cli/README.md#check-application-compatibility) inspects native
connections and reports blockers and unverified application obligations without
starting workloads. Kubernetes accepts rendered workload manifests with
`--input-file`. New installations repeat the check before enrollment.

The installed package contains its deployment recipes and uses published or prebuilt
images; it requires no external source checkout. The [CLI guide](cli/README.md) explains
adapter prerequisites and lifecycle boundaries. Application deployment and demo verification
remain with their owners. Build the CLI documentation site locally with `make cli-docs`.

The Docker and Minikube demos build each application's shared sources under
[`demos/`](demos/README.md) and use the installed CLI
for setup operations and compatibility checks. Their platform prerequisites and
live qualification remain in the [demo guides](demos/README.md).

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
