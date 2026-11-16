# IoC Scaling CLI

The installable Python CLI/API lives here; repository policy, licensing, CI and
Make commands are owned at the monorepo root.

```sh
# From the repository root:
make cli-install
cli/.venv/bin/ioc-scaling --help
# Or install into an existing environment:
python3 -m pip install ./cli
```

Use `make cli-check` and `make cli-build` at the root. Documentation tools remain
available locally through `make cli-docs`; documentation CI/publication is deferred.

## Imported runtime baseline

Imported from `cisco-eti/ioc-scaling-setup` at
`9cff93f564dfdf6969e65a232751cf1b12148e3a`, the package still bundles the proxy snapshot
`a41d07caf93dada0de66a7783c9bd99601d81d4b` and CF platform snapshot from
[src/ioc_scaling/assets/provenance.json](src/ioc_scaling/assets/provenance.json).
This import preserves the historical resources and records their checksums, with
the bootstrap Python import rename documented in asset provenance. Current proxy main
has since moved to CFN-only audit and added OpenShell on Kubernetes. The imported
CLI still supports OpenShell on Compose only and its historical bundled runtime;
this imported baseline predates the current native runtime contract.
Use the current native proxy entry points for the current runtime until that
contract migration is implemented and qualified. The usage below describes the
imported package contract. Published standalone releases/docs remain owned by the
original setup repository; this import does not publish a second package or site.


An installable Python helper for configuring a MAS with the IoC Scaling
Enforcement Proxy. Select Envoy or SHADi on Docker Compose or Kubernetes, or OpenShell on Docker Compose, and use
an existing CF/OXP platform or deploy one. MAS registration and CE management
are independently optional.

The package includes a CLI and a Python API. It reuses the proxy's installation
controller and ships versioned installation resources. Generic installations do
not require a sibling proxy or CF deployment checkout. The NOA integration keeps
its native application checkout and explicitly selected local build sources.

## Install and start

Python 3.10+ on Linux or macOS is required. From the repository root:

```sh
make cli-install
source cli/.venv/bin/activate
ioc-scaling init
```

`init` opens a terminal assistant with arrow-key selections. Select **NOA** for
its ready integration, or **Other MAS** for generic installation inputs. The NOA
assistant reads an existing native `.env` and asks only for missing gateway/model
settings. API keys are masked. It prepares the native platform inputs, component
choices and application integration; no handwritten adapter routes or bootstrap
scripts are required.

## Ready NOA setup

Keep the NOA application checkout (Compose/Helm recipes, application transport,
UI, CE policy and verification). Install this package in the Python environment
used to launch the demo, then:

```sh
ioc-scaling --config noa-setup.yaml init --profile noa \
  --source /path/to/ioc-scaling-enforcement-proxy
ioc-scaling --config noa-setup.yaml plan
ioc-scaling --config noa-setup.yaml up
# Separate functional enforcement campaign:
ioc-scaling --config noa-setup.yaml verify
```

Choose Envoy or SHADi and Compose or Minikube independently. `up` acquires/builds
the selected images, prepares local infrastructure, initializes CF/OXP when
managed, creates or reuses exact canonical identities, deploys/associates the
Demo CE when selected, and waits for native runtime activation. Minikube includes
Calico/Istio preparation, immutable image loading and the existing isolated Envoy
ABI qualification. Current per-Pod grants and delivered identity projections are
checked before successful activation. An ordinary `up` does not run the complete
application enforcement campaign.

The NOA profile is an explicit **local development integration**. Its application
names, Compose project, Kubernetes namespaces and protocol integration are those
of the native demo. An installation name does not create a second isolated NOA
stack. Existing production clusters use the generic/native profile route below.

```sh
# Noninteractive example; provide the native LLM settings once.
ioc-scaling --config noa-setup.yaml init --non-interactive \
  --profile noa --source /path/to/proxy --env-file /path/to/noa.env \
  --adapter envoy --infra docker-compose --images local
# Existing canonical MAS: --identity-file /path/to/identities.yaml
# Existing native CF/OXP stack: --platform external --platform-env /path/to/cf.env
# CE managed elsewhere: --ce none
# Reuse application images already built locally: --no-build
```

`--images local` builds current product sources when builds are enabled, requiring
the original private-module access/toolchain. `--images pull` acquires the selected
published product images; the application integration/UI may still be built from
the native application sources. The published images must implement the packaged
runtime contract. `--no-build` reuses already built application images. No images
are acquired during `init` or `plan`.

An existing owner environment keeps its original path during activation, preserving
the controller's enrollment key. `init` leaves that file unchanged; `up` fills
missing defaults and persists native selections through the extracted lifecycle.
Existing `.local` registration receipts, canonical identities and adapter-transition
journals remain in the application scope. Existing CF environment references are
imported when present; `--platform-env` selects one explicitly. Migrated Compose
installations retain the original platform project directory and extra Compose
files, since that directory participates in the controller's enrollment key.
Keep the original CF credentials when adopting an existing database.

With `--platform external`, this profile expects the native CF/OXP service contract
already available on the selected Compose network/Minikube namespace. It does not
start/replace those components. Kubernetes refuses to remove excluded dependencies
from an existing mixed Helm release: keep that release's original ownership.
`--ce none` similarly leaves CE deployment/association to its owner. Custom CEs and
arbitrary external endpoint topologies use the generic configuration.

Current native demo entry points are documented in the
[proxy README](https://github.com/ioc-project/enforcement-proxy/blob/main/README.md).
The CLI examples below refer to its pinned integration contract, pending migration in `55mb`.

OpenShell is supported on Docker Compose with `--adapter openshell`. The NOA
profile uses the native shared backend and manages its OpenShell preparation,
gateway and identity projection through the application checkout. Select native
registration (`--mas register`); arbitrary existing identity attachment is not
supported by the NOA OpenShell flow. Its captured registration receipts are reused
on subsequent runs. Generic OpenShell integrations require an authenticated gateway
and middleware settings in the protected runtime environment; see the bundled
[integration environment](src/ioc_scaling/assets/proxy/deployments/compose/enforcement-proxy-runtime/integration.env.sample).
Kubernetes supports Envoy and SHADi only.

The bundled proxy resources track main revision
`a41d07caf93dada0de66a7783c9bd99601d81d4b`. Kubernetes physical Deployment names
now match the proxy's native Compose names; Service aliases remain stable. Existing
canonical identity artifacts must describe the current physical workload names and
selected `DEMO_CONTAINER_PREFIX`. The helper refuses mismatched identities rather
than changing registered ownership implicitly.

## Ready profiles for another MAS

An application can provide one YAML profile alongside its native files:

```yaml
schema_version: 1
name: travel
defaults:
  platform:
    mode: external
    cf_address: cfn:9003
  mas:
    mode: register
    registration_file: registration.yaml
  ce:
    mode: none
deployments:
  docker-compose:
    proxy:
      project: travel
      compose_files: [compose.yaml]
      env_file: runtime.env
  kubernetes:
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
  shadi: {}
```

Add the platform endpoints/CFN selection required by registration to `defaults`,
and supply infra-specific registration files where workload references differ.
All native paths resolve relative to the **profile file**, even if the generated
installation lives elsewhere. Each deployment/adapter can override the component
settings. The existing generic engine validates the selected profile before writing
configuration; it runs no application hooks or shell from the profile.

```sh
ioc-scaling init --non-interactive --profile ./application.yaml \
  --adapter envoy --infra docker-compose
ioc-scaling up
```

Use `--profile generic` to generate starter inputs for an application that has no
profile yet. This path requires its native files and canonical workload mappings;
it does not invent an arbitrary application's deployment or transport behavior.

For automation, provide explicit choices:

```sh
ioc-scaling --json init --non-interactive \
  --name travel --adapter envoy --infra docker-compose
ioc-scaling --config setup.yaml doctor
ioc-scaling --config setup.yaml plan
# Fill the required inputs before applying.
ioc-scaling --config setup.yaml up
```

Paths inside the configuration resolve relative to that configuration file.
`--config` and `--json` work before or after the subcommand. `NO_COLOR` and
`--no-color` disable colors. Redirected output and JSON mode never prompt.

## Installation choices

| Setting | Choices |
|---|---|
| `adapter` | `envoy`, `shadi` |
| `infra` | `docker-compose`, `kubernetes` |
| `kubernetes.provider` | `existing`, `minikube` |
| `platform.mode` | `external`, `managed` |
| `mas.mode` | `existing`, `register` |
| `ce.mode` | `none`, `existing`, `demo`, `custom` |
| `proxy.images` | `pull` published images, `local` already acquired images |

Choices are saved per installation. `up` never invents identities or silently
chooses a different cluster. The public runtime continues to watch the selected
identity file. Update installation settings through the owner configuration and
rerun `up`; private generated state is not an editing interface.

## Existing MAS

Set `mas.mode: existing` and supply its complete `mas.identity_file`.
[examples/identities.yaml](examples/identities.yaml) shows agent, MCP and external
provider mappings. IDs are opaque registered identifiers. MCPs retain their MCP
resource IDs. The MAS ID alone is insufficient.

Workload references select exact local resources:

```yaml
# Compose
workload_ref: compose:travel/service:planner
# Kubernetes
workload_ref: kubernetes:agents/Deployment:planner
```

Workspace is `default`. The owner supplies correct CFN membership; the proxy
runtime does not query CFN to infer identities from names, endpoints or URLs.

## Register a MAS

Set `mas.mode: register` and fill `mas.registration_file` using
[examples/registration.yaml](examples/registration.yaml). Supply an explicit
`platform.cfn_id`, or the exact unique online `platform.cfn_name`. The built-in
default workspace must be bound to that CFN.

```sh
ioc-scaling request /api/cognition-fabric-nodes --json
ioc-scaling bind-workspace --dry-run
ioc-scaling bind-workspace
ioc-scaling register --dry-run
ioc-scaling register
```

`bind-workspace` only binds an unbound default workspace or retains its existing
matching binding. It refuses to replace another CFN's binding. A managed platform
can opt into this step with `platform.bind_workspace: true`; starter managed
configurations enable it. A changed managed binding triggers a CFN restart so
the node reads its workspace. External platform owners handle their own reload.

Registration generates canonical agent/provider IDs, verifies retained records,
captures server-assigned MCP IDs, and writes `identities.yaml`, `mas-id` and a
private creation receipt. The MAS name receives an operation UUID suffix so
ownership can be verified independently of an existing display name.
Repeated registration resumes the same owned operation. Changed registration
inputs require a new installation/operation rather than silently modifying a MAS.

If the creation response was lost, the helper does not POST again:

```sh
ioc-scaling register --recover-mas-id EXACT_OWNED_MAS_ID
```

## Docker Compose proxy

Set `proxy.compose_files` to the application's native Compose files,
`proxy.project` to its exact project and `proxy.env_file` to the protected
installation environment. `platform.cf_address` must be reachable from the
enforcement containers. Fill the generated `runtime.env` with qualified image
references, journal trust and runtime settings. It uses the upstream literal
dotenv parser; environment files are never evaluated as shell code.

`up` prepares installation inputs and delegates enrollment to the packaged public
runtime. The controller generates adapter routes, credentials, bindings and
application steering. Persistent controller state uses the native Docker volume
selected by that runtime. The helper does not run a second controller on the host.

Published images must match the bundled upstream contract. Supply explicit
qualified tags/digests in `runtime.env`; the upstream image resolver's defaults
are not a release compatibility guarantee. Local images are built in their
owning repositories and consumed with `proxy.images: local`. This package does
not bundle Go/Rust sources or build product images.

## Kubernetes and Minikube

Set `kubernetes.context`, `namespace`, `operator_namespace` and `release` explicitly.
The current kubectl context is never changed. Set `proxy.values_file` to the
native installation values; see [examples/proxy-values.yaml](examples/proxy-values.yaml).
The helper merges canonical identities into those values and uses the bundled
public proxy Helm chart. Secret values belong in existing Kubernetes Secrets.

The cluster must satisfy the upstream profile's prerequisites: enforced
NetworkPolicy, supported workloads and, for Envoy, compatible Istio/CNI, its
telemetry provider and a qualified release-bundle ConfigMap. SHADi needs qualified
immutable host/verifier images. Journal trust is installation-owned. The generic helper
does not create a production PKI or qualify arbitrary images.

`kubernetes.provider: minikube` starts the explicitly selected local profile using
the configured `cpus` (default 6) and `memory_mib` (default 8192). Adapter-specific
cluster prerequisites still need to be provisioned. A Minikube start is not proof
of policy enforcement or proxy activation.

After Helm applies, `up` waits for the exact desired workload bindings, current
identity revision, observed generation, matching applied generation and unexpired
runtime grants. It reports a failure if qualification does not complete.

Changing an owned Kubernetes workload between Envoy and SHADi remains subject to
the controller's transition restrictions. Do not assume an in-place adapter
change is supported; retire and replace the physical workload through its native
application deployment while preserving the logical identity artifact.

## Optional CF and OXP

With `platform.mode: external`, supply existing management, CF and OXP endpoints.
Management authentication uses the environment variable named by
`platform.token_env` (default `IOC_SCALING_TOKEN`); tokens are never saved by `init`.

With `platform.mode: managed` on Compose, fill `platform.env_file`. The package
includes the CF/OXP deployment recipe and its initialization resources, excluding
the sample MAS, CE and separate mediation deployment. It materializes private
working files under the installation state directory. The default Compose project
is the application's project, so components share its ordinary project network.
If you select separate projects, configure their native networks explicitly.

You can provide `platform.compose_files` instead. On Kubernetes, provide the
platform's native `chart` plus `values_files`, or `manifests`. Use `namespace` and
`release` to scope it. The generic engine does not translate Compose into Kubernetes. The NOA profile uses its existing native Helm recipes.
For `platform-stop`, explicitly list Kubernetes `workloads`, such as
`[deployment/ioc-scale-cfn-svc, deployment/oxp-api]`; PVCs and other resources remain.

```sh
ioc-scaling platform-up --dry-run
ioc-scaling platform-up
ioc-scaling platform-stop
```

Management/OXP URLs are helper-facing endpoints. Container-facing CE endpoints
can differ: set `ce.cfn_url` and `ce.oxp_url`. The built-in managed platform uses
its native service names for those connections.

## Optional Cognition Engine

- `none`: leave CE deployment and association to the platform owner.
- `existing`: associate an exact `ce_id` already online on the selected CFN.
- `demo`: deploy the published Demo CE using an explicit `image`, `policy_file`,
  advertised gRPC `address` and advertised `health_url` ending in `/healthz`.
- `custom`: supply native `compose_files` or a Kubernetes `chart`/`manifests`.
  The CE implements the CFN contract and its own registration/readiness behavior.

Association checks the exact MAS/workspace, selected online registration and CE
health. Use `ce.readiness_url` when the registry's health URL is not reachable from
the helper. The Kubernetes Demo CE is checked through the selected service API
proxy instead. Compose Demo CE publishes its HTTP port on loopback; `http_port`
defaults to 18000. `ce.ports` can supply native Compose port mappings.

Without a `ce_id`, provide the exact `address` and `type` (default `CASA`);
selection must produce exactly one online CE on the selected CFN.

The starter Demo CE policy has empty rule arrays. Supply the intended policy;
the starter file is not a demonstration of blocking. Entire JSON string values
`@identity:planner`, for example, resolve from the registration manifest keys.
Existing identities can supply explicit `ce.identity_aliases`. Policy/MAS changes
trigger CE recreation or rollout; identical inputs keep the same generation.

```sh
ioc-scaling ce-up
ioc-scaling associate-ce
```

`none` means optional CE management by this helper. Functional enforcement still
requires an appropriate CE association in the platform.

## Inspection and retirement

```sh
ioc-scaling status --json
ioc-scaling logs --component proxy --tail 100
ioc-scaling logs --component ce --service ioc-scale-cf-demo-ce
ioc-scaling port-forward --service api --local-port 19000 --remote-port 9000
ioc-scaling down --dry-run
ioc-scaling down
```

Kubernetes logs require an exact `--service` deployment name. Logs are explicit
component output and may contain application content. `request` supports bounded
GET reads under `/api/` only and redacts credential-shaped fields.

`plan` and lifecycle `--dry-run` do not contact management APIs, acquire images,
create state or run native tools. `doctor` checks local tools, resource integrity
and input files; it does not claim live CF/OXP/CE or network qualification.

For generic installations, `down` retires the selected proxy bindings and stops the managed CE. It retains
platform services, databases, volumes, application data and unrelated installations.
It does not delete the MAS registration. Kubernetes retains the controller/shared
runtime and publishes empty desired membership so admission is retired before
returning. Protected interception can remain until native workload replacement.
Installation and dependency scopes are recorded privately; changed scopes are
rejected during retirement. Never hand-edit private state to bypass those checks.
The NOA integration preserves its native stop/retirement flow and application state.

## Python API and JSON

```python
from ioc_scaling import Setup

setup = Setup('/absolute/path/setup.yaml')
preview = setup.plan('up')
diagnostics = setup.doctor()
# Execute only when the owner is ready:
result = setup.up()
```

For a NOA configuration, use `from ioc_scaling.profiles import ProfileSetup`
and `ProfileSetup('/absolute/path/noa-setup.yaml').run('up')`. The CLI selects
the appropriate engine automatically.

`--json` emits one object on stdout: `{"ok": true, "data": ...}` or
`{"ok": false, "error": {"code": "...", "message": "..."}}`. Failures return a
nonzero exit status. Native command errors omit captured output and credentials.
Port forwarding runs in the foreground and emits its completion envelope only
when the forwarding process exits. Ctrl+C terminates that forwarding operation.

## Development and provenance

Run these commands from the monorepo root:

```sh
make cli-check
make cli-build
```

The root `.github/workflows/setup-cli.yml` owns the package matrix and installed
wheel checks. The CLI version has one source in `src/ioc_scaling/__init__.py`;
build metadata reads it automatically. Package metadata keeps
`Private :: Do Not Upload`. Release automation belongs to the monorepo and is
not configured separately for this component.

Tests cover CLI choices, the assistant, HTTP registration/recovery, canonical MCP
IDs, deployment previews, scope protection, readiness, health and secret-safe
failures. Native Helm rendering tests run when Helm is installed. Live CF/OXP,
registry/image compatibility and the full native enforcement campaigns are
separate validation; no such deployment is performed by the unit suite.

[Bundled resource provenance](src/ioc_scaling/assets/provenance.json) records
upstream repositories, exact revisions and file hashes. The Compose platform
transformation is recorded there. Refresh snapshots deliberately against their
owning repositories and rerun package/rendering checks. Product logic and images
remain owned by those repositories; demo-specific application/policy/verification
stays in the native demos directories.

## Documentation development

The site uses [Zensical](https://zensical.org/), with the IoC palette from the proxy
frontend and a text-only identity. Documentation tooling requires Python 3.11+ and is separate
from the CLI's runtime dependencies:

```sh
cli/.venv/bin/python -m pip install -e './cli[docs]'
make cli-docs
make cli-docs-serve
```

`scripts/docs_content.py` generates guides from the maintained sections above,
and the CLI reference from its parser.
Edit those sources rather than generated files under `docs/guide/`,
`docs/reference/`. The homepage, troubleshooting and
theme assets live in `docs/`; navigation lives in `zensical.toml`. The repository
link override in `overrides/` avoids anonymous API requests for private repo statistics.
Regenerate after changing source content; the preview server watches generated files.

Documentation remains local while its place in the monorepo is undecided.

Owned by the `ioc-scaling-enforcement-proxy` team.
