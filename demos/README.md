<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC Enforcement Proxy demos

For your first CF/NOA run, use the
[CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/).
The runtimes below are the proxy's **developer qualification harnesses**, not a
duplicate introductory setup. Read the
[workflow handoff](docker-compose/noa/README.md#switch-demo-workflows)
before moving between CF's `task` workflow and the proxy demo workflow.

These developer runtimes use the installed [setup CLI](../cli/README.md) for
registration, workspace binding, platform/CE operations and proxy enrollment.
The installed launcher prepares native inputs and delegates those operations to the CLI.
Application builds, gateway prerequisites and scenario verification remain
demo-owned. The CLI has no built-in NOA or Example MAS profile.

## Single-file onboarding

From the repository root, install the CLI and this checkout's editable launcher
in the same virtual environment. Complete the selected demo's prerequisites,
including its protected environment and CF settings. The published CLI 0.7.0
predates the application launcher integration.

```sh
python -m pip install -e ./cli -e ./demos
ioc-proxy-cli plan -f demos/docker-compose/noa/ioc.yaml
ioc-proxy-cli doctor -f demos/docker-compose/noa/ioc.yaml
ioc-proxy-cli up -f demos/docker-compose/noa/ioc.yaml
ioc-proxy-cli status -f demos/docker-compose/noa/ioc.yaml
# When finished
ioc-proxy-cli down -f demos/docker-compose/noa/ioc.yaml
```

Use the same commands with one of these files.

| Application | Docker Compose | Minikube |
| --- | --- | --- |
| NOA | [Docker YAML](docker-compose/noa/ioc.yaml) | [Minikube YAML](mini-kube/noa/ioc.yaml) |
| Example MAS | [Docker YAML](docker-compose/example-mas/ioc.yaml) | [Minikube YAML](mini-kube/example-mas/ioc.yaml) |

Each file selects Envoy by default. For OpenShell, complete its prerequisites
and set `proxy.adapter` to `openshell` before startup. Keep the same adapter
for status and shutdown. Use a private copy beside the original file if needed.
The launcher checks that the file belongs to its installed checkout and demo
directory. Reinstall the editable launcher when switching checkouts.

`plan` and `up --dry-run` preview the lifecycle offline. With `mas.mode: register`,
`up` can create CF records on first use and reuses the installation's receipts.
It runs native preparation, registration, CE setup and activation checks
in order. No prior launcher invocation is needed. Keep credentials in the
protected environment. For verification, use the existing scenario command,
for example `ioc-proxy-cli app verify -f demos/docker-compose/noa/ioc.yaml`.

The tracked `ioc.yaml` is the only onboarding file you edit. The launcher
maintains private state under `.local/ioc-proxy-cli/`, scoped by profile on
Minikube. Its generated `ioc.yaml` uses staged activation and references
canonical identities and native inputs. Keep it with the operation receipts.
Never commit or copy the private directory between installations.

## Demo layout

Each application has one source and test directory under
[`applications/`](applications/README.md), consumed by Docker and Minikube.
Infrastructure directories retain their manifests, onboarding inputs and
qualification. Demo enrollment uses the CLI's compatibility check before native
proxy changes; unresolved application/runtime obligations still require `verify`.

- [Example MAS developer guide](docker-compose/example-mas/README.md): independent agents, MCP and real Observe SDK.
- [Docker Compose](docker-compose/README.md): NOA Envoy and OpenShell deployments.
- [Example MAS on Minikube](mini-kube/example-mas/README.md): native full stack with Envoy or OpenShell.
- [Minikube](mini-kube/README.md): independent Kubernetes application and installation values.
- [NOA guide](docker-compose/noa/README.md): onboarding, canonical identities and verification.

## Single entry point

OpenShell works with Docker and Minikube. Select `openshell` in the YAML before running any operation.
The [Docker profile](docker-compose/noa/openshell/README.md) and
[native Minikube guide](mini-kube/noa/README.md) own their onboarding and prerequisites.
Both use an authenticated v0.1.6 gateway and the existing CF/SCOPE services. OpenShell
keeps the complete six-role owner identity artifact and selects the moderator,
three specialists and MCP server as five native sandboxes; `noa` remains routing-only
ingress. Full verification requires an independent model receiver counter and explicit
outage opt-in; focused `mcp-verify` needs neither. Audit goes directly to CFN with no
local fallback.

The [2026-11-13 public launcher campaign](mini-kube/noa/docs/validation.md#public-openshell-make-launcher-2026-11-13)
passed 14 real CF/OXP cases twice, including independent execution and persisted audit
checks, then exercised `down` → `attach` and focused MCP verification. The validation
record also preserves the earlier generic Kubernetes backend campaign. Each result
qualifies its recorded revision and local environment, not production use.

Use `ioc-proxy-cli app <operation> -f <file>` for application-specific tasks.
Each launcher accepts only its supported operations. For example, after startup:

```sh
ioc-proxy-cli app verify -f demos/docker-compose/noa/ioc.yaml
ioc-proxy-cli app logs -f demos/docker-compose/noa/ioc.yaml
```

The CLI passes the active Python interpreter to the driver. Set `DEMO_BUILD=false`
to reuse images, or set `DEMO_IMAGES=local` or `DEMO_IMAGES=pull` to override
the installation's image policy. Keep the adapter in `proxy.adapter` and choose
the infrastructure by file path. For a platform-only start, select
`mas.mode: existing` and follow the demo's guide to supply canonical identities.

[ADR0044](../docs/decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md)
owns adapter setup: the controller combines native application connections with
complete canonical IDs and generates adapter configuration and credentials.
Docker uses the public runtime Compose recipe. Kubernetes uses native workload
and operator values. Each demo owns its application, onboarding, verification and
UI files; there are no cross-demo imports, build contexts or symlinks.
There is no legacy setup flow or runtime CFN identity resolution.

Use `DEMO_IDENTITY_FILE=/absolute/identities.yaml ioc-proxy-cli app attach -f <file>` to adopt an existing MAS. The artifact supplies every
agent, MCP and provider identity plus MAS_ID and the fixed `default` workspace.
The runtime does not choose records by names or URLs.

`doctor` and `config` validate inputs without printing secrets; they are not live
enforcement qualification. `verify` retains native Observe/CE checks and compares
canonical MAS/member IDs in audit records. Envoy governs outbound A2A/MCP/LLM;
OpenShell selects configured inspected HTTP/1.x A2A, MCP `tools/call` and
model requests; browser ingress and opaque TLS remain outside that scope. See each
guide for dated evidence and explicit coverage limits.

`down` retires the selected installation and stops demo workloads while retaining
platform services, databases and volumes. Fixed CF ports are shared: manage
competing stacks explicitly. No cleanup command prunes unrelated Docker objects.
