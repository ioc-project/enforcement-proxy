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
before moving between CF's `task` workflow and this repository's `make demo` workflow.

These developer runtimes use the installed [setup CLI](../cli/README.md) for
registration, workspace binding, platform/CE operations and proxy enrollment.
`make demo` prepares native inputs and delegates those operations to the CLI;
application builds, gateway prerequisites and scenario verification remain
demo-owned. The CLI has no built-in NOA or Example MAS profile.

## Single-file onboarding

Install this checkout's lifecycle contract 4 in the Python environment used by
`make demo`. The published 0.6.0 CLI predates staged activation.

```sh
python -m pip install -e ./cli
# After preparing the selected demo's prerequisites and owner environment
make demo name=noa infra=docker adapter=envoy action=up
make demo name=noa infra=docker adapter=envoy action=verify
ioc-proxy-cli --config demos/docker-compose/noa/.local/ioc-proxy-cli/ioc.yaml compatibility
```

Use `name=example-mas`, `infra=mini-kube` or `adapter=openshell` with the
corresponding guide below. The launcher generates one version 2 document for
each installation. Docker stores it at `.local/ioc-proxy-cli/ioc.yaml` inside
the demo. Minikube inserts the selected profile before `ioc.yaml`. Registration,
CE setup, enrollment, status and retirement use that same path as the launcher
discovers the required inputs. A platform-only start can populate it incrementally.

Keep editing the protected owner environment. The launcher refreshes the YAML
from those settings and native inputs. It references the canonical identity,
Compose files, Helm values and guarded patches by path. It preserves separate
operation receipts for recovery. Never commit the generated directory or copy it
between profiles. Use the [staged lifecycle](../cli/README.md#application-owned-setup-sequencing)
through the launcher so application readiness and activation checks run in order.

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

OpenShell is available through both `infra=docker` and `infra=mini-kube`:
`make demo name=noa adapter=openshell infra=mini-kube action=up|attach|verify|mcp-verify|down`.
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

```sh
make demo name=noa adapter=envoy infra=docker action=doctor
make demo name=noa adapter=envoy infra=docker
make demo name=noa adapter=envoy infra=docker action=verify
make demo name=noa adapter=envoy infra=docker action=down
make demo-help
```

Use `adapter=openshell` or `infra=mini-kube` for the other profiles. Defaults are
`adapter=envoy`, `infra=docker`, `action=up` and `build=true`. NOA defaults to
`images=local`; Example MAS defaults to published images. Existing protected
installation selections can override defaults; consult the selected demo guide.
`build=false` reuses acquired images. Published image mode uses `images=pull`.

[ADR0044](../docs/decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md)
owns adapter setup: the controller combines native application connections with
complete canonical IDs and generates adapter configuration and credentials.
Docker uses the public runtime Compose recipe. Kubernetes uses native workload
and operator values. Each demo owns its application, onboarding, verification and
UI files; there are no cross-demo imports, build contexts or symlinks.
There is no legacy setup flow or runtime CFN identity resolution.

`bootstrap=yes` explicitly provisions CFN demo records and captures IDs once.
`bootstrap=no` starts the platform; adopt an existing MAS with
`action=attach identity=/absolute/identities.yaml`. The artifact supplies every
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
