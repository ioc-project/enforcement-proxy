<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC Enforcement Proxy CLI

Configure a multi-agent system (MAS) with the IoC Enforcement Proxy.
Choose Envoy or OpenShell on Docker Compose or Kubernetes, connect an
existing CF/SCOPE platform or deploy a managed stack, and optionally manage a
Cognition Engine (CE).

The command and Python distribution are named `ioc-scaling`; the Python import
is `ioc_scaling`.

The package includes a CLI, a Python API and versioned installation resources.
Setup uses published container images and bundled deployment assets; it does not
require a proxy, CF or application source checkout. You supply your MAS's native
Compose files or existing Kubernetes workloads, registered identities or a
registration manifest, endpoint credentials and the selected adapter's prerequisites.
The CLI enrolls those workloads; their application deployment remains yours.

## Install and start

Python 3.10+ on Linux or macOS is required. From the monorepo root:

```sh
make cli-install
source cli/.venv/bin/activate
ioc-scaling init
# Or install into an existing environment:
python3 -m pip install ./cli
```

The colored terminal assistant asks for the installation name, adapter,
infrastructure, existing cluster or Minikube, managed or external CF/SCOPE,
existing MAS identities or registration, and optional CE. It writes configuration
and starter input files without acquiring images or starting services.

Supply your runtime inputs, then inspect and apply:

```sh
ioc-scaling --config setup.yaml doctor
ioc-scaling --config setup.yaml plan
ioc-scaling --config setup.yaml up
```

Install Docker with Compose for Compose deployments; Kubernetes deployments need
kubectl and Helm, plus Minikube when selected. Image registry access, network
connectivity, cluster permissions, secrets and qualified adapter images must be
available in your environment. Package installation and offline checks do not
establish live compatibility or enforcement.

## Configure your MAS

First check [agent onboarding prerequisites and environment variables](https://ioc-project.github.io/enforcement-proxy/quickstart/agent/).
The supported connection settings, activity metadata and adapter trust are required;
adding arbitrary agent containers is not automatic compatibility.

For a noninteractive Compose setup, supply the files you already own:

```sh
ioc-scaling --config setup.yaml init --non-interactive \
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

| Setting | Choices |
|---|---|
| `adapter` | `envoy`, `openshell` |
| `infra` | `docker-compose`, `kubernetes` |
| `kubernetes.provider` | `existing`, `minikube` |
| `platform.mode` | `external`, `managed` |
| `mas.mode` | `existing`, `register` |
| `ce.mode` | `none`, `existing`, `managed`, `custom` |
| `proxy.images` | Compose proxy runtime: `pull` published images, `local` images already built/acquired |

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
adapters:
  envoy: {}
  openshell: {}
```

```sh
ioc-scaling init --non-interactive --profile ./application.yaml \
  --adapter envoy --infra docker-compose
```

`--profile` accepts a file path. The CLI ships no built-in application profiles.
Profile paths resolve relative to the profile file, even when the resulting
installation is written elsewhere. Deployment and adapter sections can override
defaults. Selection files contain declarative inputs and cannot run hooks or shell
commands. Unlike starter initialization, profile initialization validates an `up`
plan before writing the configuration, so selected input files and complete
identities or registration mappings must already exist. It does not generate
starter inputs. Input-file flags such as `--env-file` cannot be combined with
`--profile`; put those paths in the selection file.

## Existing MAS

Set `mas.mode: existing` and supply the complete `mas.identity_file`.
[examples/identities.yaml](examples/identities.yaml) shows agent, MCP and external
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

Set `mas.mode: register` and fill `mas.registration_file` using
[examples/registration.yaml](examples/registration.yaml). Select an explicit
`platform.cfn_id` or exact unique online `platform.cfn_name`. The default
workspace must be bound to that CFN.

```sh
ioc-scaling request /api/cognition-fabric-nodes --json
ioc-scaling bind-workspace --dry-run
ioc-scaling bind-workspace
ioc-scaling register --dry-run
ioc-scaling register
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
ioc-scaling register --recover-mas-id EXACT_OWNED_MAS_ID
```

Keep the receipt and identity artifacts; deleting state and registering again can
create a different MAS.

## Docker Compose proxy

Set `proxy.compose_files` to your native MAS Compose files, `proxy.project` to its
exact project and `proxy.env_file` to the protected runtime environment.
`platform.cf_address` must be reachable from enforcement containers. Fill
`runtime.env` with qualified images, CF connection/TLS and adapter settings; see
the [runtime environment sample](src/ioc_scaling/assets/proxy/deployments/compose/enforcement-proxy-runtime/integration.env.sample).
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
[examples/proxy-values.yaml](examples/proxy-values.yaml). The helper merges
canonical identities and applies the bundled public proxy Helm chart against your
existing workloads. Secret values belong in Kubernetes Secrets.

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

With `platform.mode: external`, supply existing management, CF and SCOPE endpoints.
Management authentication uses the variable named by `platform.token_env`
(default `IOC_SCALING_TOKEN`); `init` does not save tokens.

With `platform.mode: managed`, the package supplies CF/SCOPE Compose resources and
a Kubernetes platform chart, including their databases and initialization assets.
Bundled Compose publishes APIs, OTLP and diagnostic ports on `127.0.0.1` only;
Redis and the internal event exporter are not published. Container peers use
service DNS on the platform network. Remote clients require an explicitly secured
deployment, not the default local recipe; customize `platform.compose_files` for
that deployment rather than exposing unauthenticated internal services.
Fill `platform.env_file` for the bundled Compose or Kubernetes platform; the
Kubernetes recipe derives its credentials Secret and runtime settings from this
file. Working files are materialized privately under the installation state
directory. For Compose, use the MAS's project/network or configure cross-project
networking explicitly.

Use `SCOPE_API_IMAGE` or `SCOPE_REGISTRY` / `SCOPE_API_IMG_TAG` in
`platform.env_file` to select the [SCOPE CF integration API](../docs/dependencies.md#scope-cognition-fabric-integration).
`SCOPE_ANALYTICS_API_IMAGE` and `OXP_API_IMAGE` remain full-image compatibility aliases.
`SCOPE_IMG_TAG` selects normalization; `SCOPE_EVENT_EXPORTER_IMG_TAG` or
`SCOPE_EVENT_EXPORTER_IMAGE` selects the bundled event exporter. The API service is
`ioc-analytics-api`; the public `platform.oxp_url` field remains compatible.

Only normalization runs in the background. The exporter receives OTLP logs and
defaults to no callbacks. Compose owners can supply `EVENT_EXPORTER_CONFIG_FILE`;
standalone Helm owners can override `platform.configs.event-rules.yaml`.
See the [migration notes](../docs/dependencies.md#existing-deployment-migration)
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
ioc-scaling platform-up --dry-run
ioc-scaling platform-up
ioc-scaling platform-stop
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
ioc-scaling ce-up
ioc-scaling associate-ce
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
ioc-scaling config
ioc-scaling status --json
ioc-scaling logs --component proxy --tail 100
ioc-scaling port-forward --service api --local-port 19000 --remote-port 9000
ioc-scaling down --dry-run
ioc-scaling down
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
`register`, `bind-workspace`, `associate-ce`, `ce-up`, `platform-up` and
`platform-stop`; select one with `plan --action ACTION` (default `up`).
These choices come from the [command parser](src/ioc_scaling/cli.py);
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
and `doctor` remain offline and do not verify the live daemon identity.

Legacy receipts without `docker_engine_id` fail closed and are never automatically
upgraded from the currently selected daemon. Keep the original receipt and state;
do not delete or edit them to bypass the check. Recover the original engine and
verify ownership using backups and native deployment evidence. For a legacy
installation, an owner must retire the exact verified resources with native
tooling, retain the old state as a backup, then initialize a new installation with
separate state before redeploying. There is no automatic legacy adoption command.

## Python API and JSON

```python
from ioc_scaling import Setup

setup = Setup('/absolute/path/setup.yaml')
preview = setup.plan('up')
diagnostics = setup.doctor()
result = setup.up()
```

For commands that return normally, `--json` emits one stdout object:
`{"ok": true, "data": ...}` or
`{"ok": false, "error": {"code": "...", "message": "..."}}`. Failures return a
nonzero status; diagnostic readiness is reported separately as described above.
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

The root CI owns package and installed-wheel checks. Version metadata reads
`src/ioc_scaling/__init__.py`. The package remains `Private :: Do Not Upload`;
package and documentation publication are deferred.

[Resource provenance](src/ioc_scaling/assets/provenance.json) records exact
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
