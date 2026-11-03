# deployments/

Deployment packaging for the enforcement proxy runtime and optional Istio workload operator.

> **Status:** the reproducible backend builder and opt-in local enforcement runtime Compose are present.
> One Helm chart supports explicit Envoy or SHADi runtimes and an optional operator.
> CF/OXP, Istio and qualified operator bundles remain external; see the boundaries below.

## Published releases and local environments

The Explorer UI and internal PostgreSQL are local proxy-debug facilities. The production boundary
is CFN audit persistence with no proxy-owned database or UI. Current chart defaults still select
internal storage/PostgreSQL (UI is off by default), and the CFN client is only a placeholder.
Do not treat those defaults or no-DB rendering as a qualified production deployment. The missing
CFN contract/client and production-profile qualification are tracked by `hck.2`, `hck.3`, `vpf.2`.

The deployment paths have separate image defaults:

| Path | Image defaults and purpose |
|---|---|
| [helm/ioc-enforcement-proxy](helm/ioc-enforcement-proxy/) | Published GHCR packages; source defaults use `latest`, OCI releases pin their own tag/digest |
| [local/minikube/values.yaml](local/minikube/values.yaml) | Local `dev` defaults; the helper supports published images and final user values for build/pull/load/deploy |
| [compose/enforcement-proxy-runtime](compose/enforcement-proxy-runtime/) | Local `dev` builds or explicit published image acquisition through `make dev images=pull` |

The proxy chart also contains the [optional operator](helm/ioc-enforcement-proxy/operator.md)
under `templates/operator`, disabled by default with `operator.enabled=false`.
Set `runtime.enabled=false` for an operator-only release; Istio, the CASA CRD and
qualified bundle remain external. The former sibling operator chart is consolidated
into this package, with scoped RBAC and retained optional binding CRD.

The local Minikube override is outside the chart and is not packaged into OCI releases.
The Minikube helper applies local values before final deployment overrides, including the
[optional local operator overlay](local/minikube/README.md#optional-local-operator). Local Compose configuration
does not configure a production Helm deployment.

### Relationship to the CF deployment repository

`ioc-scale-cf-deployment/enforcement` composes published proxy images into the CF
stack. Its `demos/noa-trip-planner` overlays add the native NOA applications, policy
CE, telemetry and development credentials. Our Compose demo layers onto that same
CF stack, selecting local or published proxy artifacts. Our Minikube
demo provisions an isolated CF/OXP stack and uses operator-managed A2A injection
plus the Compose-derived MCP/LLM gateway for Envoy; SHADi uses the same native
wrapper, trusted hosts, A2A routes and native MCP host as Compose.

The NOA policy, event rules, SHADi wrapper and Envoy credential helpers match the
CF demo sources. Collector and upstream DNS names differ with the service names.
Our bootstrap additionally selects a CE registered with the workspace's current
CFN, preventing association with a stale registration from another CFN.

Both NOA launchers load the CF `.env` followed by the demo `.env`, with shell
overrides winning. They accept the CF image selectors, including `OXP_REGISTRY`
and `NOA_EVENT_EXPORTER_TAG`; an explicit `DEMO_EVENT_EXPORTER_IMAGE` wins over
those exporter selectors. See [Kubernetes configuration](../demos/mini-kube/noa/docs/configuration.md).
The shared enforcement image selector below applies to both infrastructures.

Standalone deployment charts retain native Helm values and mandatory TLS/Secret
configuration. Helm does not read `.env`; pass deployment values with `--values`
or `--set`. The NOA launcher resolves its public environment expressions before
calling Helm. Successful rendering establishes configuration compatibility, not
live CF, OXP or application qualification.

[Image selection](images.md) defines the shared `images=local|pull` modes, CF registry/tag names,
complete image overrides and per-launcher configuration precedence. The NOA demo, runtime Compose
and Minikube all use that resolver. Native Helm and immutable OCI release settings remain separate.

## Build and release entry points

`make help` lists the local entry points. `make check` runs Go formatting/vet,
the backend build/tests, the complete Python helper suite and documentation checks.
Use `make frontend-build frontend-test`, `make demo-test` and `make helm-lint`
for their separate application/deployment gates. On macOS, Unix-socket tests can
exceed the kernel path limit under a long temporary directory; use
`TMPDIR=/private/tmp make demo-unit-test` if that happens.

Mediation-core and sidecar each have one canonical Dockerfile:
`Dockerfile.ioc-mediation-core` and
`Dockerfile.enforcement-proxy-runtime-sidecar` in `docker/`.
`make docker-build-backend` and `make sidecar-build` use those same files as
Compose and CI. The removed SSH variants are recoverable from Git history.
Private module builds require `GITHUB_TOKEN` as a BuildKit secret, never a
build argument. Go lockfiles are copied before sources. Downloaded modules
are cached in layers, while compilation uses a separate cache mount.
`GO_VERSION` defaults to 1.25.9; image tags can be overridden
with `MEDIATION_CORE_IMAGE`, `SIDECAR_IMAGE`, `FRONTEND_IMAGE` and `SHADI_VERIFIER_IMAGE`.

The main workflow validates scripts/workflows, backend, generated contracts,
Rust/SHADi, frontend/browser tests, demo applications, secure Helm rendering and
the existing disposable integration fixtures. Credential-dependent jobs remain
disabled for fork PRs; skipped jobs are not executed tests. Real CF smoke remains
explicit opt-in. No job deploys a cluster or runs production CE qualification.

Container images build in parallel by image and architecture on native
`ubuntu-24.04` (AMD64) and `ubuntu-24.04-arm` (ARM64) runners. The existing
`Container build` check aggregates the matrix and requires every image to pass.
SHADi normal tests run on both native architectures; its race check runs on AMD64.
The Envoy ABI matrix also uses native runners. Go compiler cache mounts are restored
and extracted by `scripts/ci/go-build-cache.sh`, then saved with `actions/cache`, separately
by image and architecture. Layer caches retain downloaded modules. Mediation-core
and SHADi runtime binaries cross-compile on the builder platform with CGO disabled;
their test stages execute on the target platform. The CGO sidecar compiles natively.
Publication imports both architecture-specific layer caches and its previous release
cache; the native-runner change applies to validation jobs, while publication retains
Buildx/QEMU for any uncached target-platform steps.

After all publication dependencies pass on a main push, CI is configured
to publish mediation-core, sidecar, Wasm installer, SHADi verifier, operator, frontend,
SHADi host and native MCP host images
as a multi-platform manifest for `linux/amd64` and `linux/arm64`, with dated tags,
full-commit SHA tags and `latest` for convenience. A matrix runs the real Envoy
ABI/mTLS gate against a matching filter/image on both architectures before publication.
The published chart pins all six enforcement images it can install by returned SHA256 digest:
mediation-core, sidecar, Wasm, SHADi verifier, frontend and optional operator.
Its `release.json` records those references and the source revision. The chart and
manifest are retained as workflow artifacts; SBOM/provenance attestations are
requested from BuildKit. This configuration is not proof of a successful remote
publication. This architecture gate does not qualify real CF/CE or full SHADi containment.

PR updates cancel superseded runs. Main publications are not cancelled by this
policy. Authentication uses the existing Vault/GitHub App configuration through
the shared `.github/actions/cfn-token` action; no new external secret is required.

## Proxy logs

For runtime Compose, set `LOG_FORMAT=console|json`, `LOG_LEVEL` and `NO_COLOR` in
`integration.env` or the shell. The defaults are `console`, `info` and colors enabled;
a nonempty `NO_COLOR` disables console colors. For Helm use `proxy.logging.format`,
`proxy.logging.level` and `proxy.logging.noColor`. These settings configure the Go
Envoy filter and SHADi verifier independently of Envoy's native log level.
See [operational events](../docs/specs/request-log.md#operational-console-logs)
and the [workflow diagrams](../docs/specs/proxy-workflows.md) to follow a decision.
## Explicit Kubernetes / Envoy

The [Helm chart](helm/ioc-enforcement-proxy/README.md) packages explicit Envoy deployments,
optional same-pod application containers, Go/Wasm init containers, the mTLS mediation-core journal
and optional PostgreSQL/PVC (`postgres.enabled=false` with `NONE`/`CFN`). It follows the sibling
`ioc-proxy` Helm conventions. Its default runtime installs no operator, CRDs or injection;
the operator is explicitly opt-in through `operator.enabled`. The package requires a
configured TLS CF endpoint and contains no CF fixture.
Run `make helm-lint` and follow the chart's install and qualification guide. The `9xf.3` manifest
increment may use a disclosed external contract fake; December release qualification remains open
until the ADR 0035/0045 production CF/CE evidence is recorded for `58t.7` and `vpf`.

## SHADi authorization image

[`docker/Dockerfile.ioc-shadi-verifier`](docker/Dockerfile.ioc-shadi-verifier) builds the
Go HTTPS/mTLS authorization adapter and runs it as non-root.
From the repository root, export `GITHUB_TOKEN` with read access to the CF module,
then run `make shadi-verifier-image` and `make shadi-verifier-image-test`. The token is
supplied only as a BuildKit secret. No image is published by these commands.

Use [`../backend/.env.sample`](../backend/.env.sample) for configuration and mount
the operator's identity/route configuration and mTLS files read-only. The CF endpoint
and audit mediation-core must be reachable from the container network. Trusted Rust hosts
own SLIM connections and call this API before sending; the Go service is not in the
SLIM message path. See the [sender contract](../docs/specs/shadi-verifier.md) and
[NOA demo setup](../demos/docker-compose/noa/README.md) for the host/configuration example.
This image does not provision hosts or external services. Native MCP sender hosts in the
NOA SHADi profile also call this verifier for `tools/call`; LLM requests remain direct there.
Accepted [ADR 0045](../docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md)
postpones this SHADi image from the December release, which carries explicit Kubernetes/Envoy
manifests (`9xf.3`) and a planned OpenShell middleware adapter. Automatic injection does not gate
December delivery, and OpenShell replaces the supervisor. The existing Compose runtime does not by itself
establish Kubernetes qualification.

## SHADi host image

[`docker/Dockerfile.ioc-shadi-host`](docker/Dockerfile.ioc-shadi-host) builds the trusted SHADi host,
`ioc-shadi-host` from [`crates/ioc-shadi-host`](../crates/ioc-shadi-host), in release mode. One binary, two roles
chosen with `HOST_ROLE`: `ingress` serves the private send socket (`/run/host/send.sock`) an application sends
through, and `http-executor` hands each authorized message to an HTTP endpoint (`HOST_EXECUTOR_URL`), which must
answer JSON `{"response": "<text>"}`. The host reads its configuration from `/credentials/host.json`.
From the repository root run `make shadi-host-image`; it needs no private-module credentials. CI builds it on
amd64 and arm64 and publishes `ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-shadi-host` after merging to `main`.

The runtime image is Python on Debian because it also carries `/opt/setup.py`
([`demos/docker-compose/noa/shadi-credentials`](../demos/docker-compose/noa/shadi-credentials)), a development
credential generator (a disposable CA and identities) that the NOA demo and the SHADi integration test run as a
one-shot. Do not use it outside development. The image is not part of the Helm chart, which installs only the
verifier; hosts are operator-supplied, see the [sender contract](../docs/specs/shadi-verifier.md).

The NOA demo (`make demo`) builds `ioc-enforcement-shadi-host:dev` from the checkout by default, like the other
enforcement images. `make demo name=noa adapter=shadi images=pull` uses the published host instead, with
`CF_REGISTRY` and `ENFORCEMENT_SHADI_HOST_TAG` from the shell or `.env`. See the
[NOA image selection](../demos/docker-compose/noa/README.md) for tags, precedence and demo-only helper builds.

## Native MCP host image

[`docker/Dockerfile.ioc-slim-mcp-host`](docker/Dockerfile.ioc-slim-mcp-host) builds the
experimental native MCP sender/receiver from [`crates/ioc-slim-mcp-host`](../crates/ioc-slim-mcp-host).
CI publishes `ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-slim-mcp-host` for amd64/arm64
after successful main builds. The NOA SHADi profile uses one image for both `MCP_ROLE=client`
and `MCP_ROLE=server`, with the existing credential and private-socket mounts.

`make demo name=noa adapter=shadi images=local` builds `ioc-enforcement-slim-mcp-host:dev`.
`images=pull` selects the published image with `CF_REGISTRY` and `ENFORCEMENT_SLIM_MCP_HOST_TAG`;
`SLIM_MCP_HOST_IMAGE` overrides the complete reference. The runtime Compose and Minikube chart
do not install MCP hosts. See [image selection](images.md) and the
[native host contract](../crates/ioc-slim-mcp-host/README.md) for version pins and coverage limits.

## Enforcement runtime Compose (opt-in)

[`compose/enforcement-proxy-runtime/compose.yaml`](compose/enforcement-proxy-runtime/compose.yaml)
provides two selectable adapter profiles, matching the two delivery flavors in
[ADR 0035](../docs/decisions/0035-proposed-delivery-sequencing.md). PostgreSQL and the
mediation-core (audit journal, read-only audit queries and runtime settings) are shared, and the React explorer is exposed
at `http://127.0.0.1:${FRONTEND_PORT:-5175}`. CF and SLIM remain external;
Compose does not create, configure or simulate CF, MAS identities or Cognition Engines.

| Selection | Services started |
|---|---|
| `adapter=shadi` | PostgreSQL, mediation-core, explorer UI, SHADi authorization API (trusted hosts are external) |
| `adapter=envoy` | PostgreSQL, mediation-core, explorer UI, Go filter installer, Rust traceparent installer, Envoy, HTTP test upstream |
| Raw Compose without a profile | PostgreSQL, mediation-core and explorer UI only; no enforcement adapter |

Use `make dev adapter=shadi|envoy infra=docker action=... images=local|pull build=true|false`,
matching the demo launcher. Defaults are `shadi`, `docker`, `up`, `images=local` and `build=true`.
The host needs Python 3 for the shared literal dotenv reader. Compose and Minikube
use that reader for quotes, escaped characters and inline comments; environment
values are never sourced or evaluated as shell commands.
The Make adapter overrides the old `RUNTIME_FLAVOR` setting; direct script callers can
still use that literal selector. The internal `agentbridge` Compose profile is preserved;
its implementation is the SHADi authorization API, not the removed relay.
Standalone Kubernetes development uses `make minikube-run` and its
[local values](local/minikube/README.md). `make demo ... infra=mini-kube` instead
selects the complete NOA demo; `make dev` supports Docker only.

`action=doctor` checks the Docker daemon, selected Compose configuration, bind sources,
SHADi configuration/certificate files and external Docker networks without starting services
or printing configuration secrets. It does not prove CF connectivity or certificate identity.
`action=up` waits for Compose running/health conditions with a 120-second timeout
(`RUNTIME_WAIT_TIMEOUT` overrides it). The distroless Go services have no container health
probe, and Envoy checks configuration validity; this is not an end-to-end readiness test.
The ordinary Envoy path recreates only Envoy after preparing services and installer
volumes. With `MCP_GUARD_ENABLED=true`, the launcher instead prepares images first,
then recreates the Envoy/backend/guard containers as one controlled boundary rollout.
The guard must finish successfully before either application starts. The namespace
anchor, PostgreSQL, mediation-core and data volumes are retained. Changing guard
mode requires `action=down` first.
`action=config` is offline but renders environment values, so do not share its output as logs.

```bash
make dev adapter=shadi action=doctor
make dev adapter=shadi action=up
make dev action=status
make dev action=logs
make dev action=down
```

### Optional Compose MCP ingress guard

Set `MCP_GUARD_ENABLED=true` in the local integration environment and select
`adapter=envoy`. The launcher adds
[`compose.mcp-guard.yaml`](compose/enforcement-proxy-runtime/compose.mcp-guard.yaml),
builds or pulls `MCP_GUARD_IMAGE` through the shared image selector, and runs its
one-shot loader before the backend and Envoy. Compose v2.24+ is required for the
overlay's reset tags. The default is disabled; the SHADi verifier-only profile
rejects it because that package hosts no MCP backend.

The standalone sample remains an HTTP echo fixture, not an MCP implementation.
The optional overlay moves it to `127.0.0.1:8001` in the trusted gateway namespace
and generates a matching bootstrap under ignored `integration-results/runtime-mcp-guard`.
For a real backend, replace the application image/configuration and optionally
supply `MCP_GUARD_ENVOY_CONFIG`, keeping the loopback endpoint. Only the namespace
anchor publishes gateway ports. External TCP/8001 is denied by the
[eBPF guard](../backend/bpf/mcp_ingress/README.md); its loader failure blocks startup.
Applications retain no `BPF`/`NET_ADMIN` capabilities. No external CF/OXP services
are installed or modified by this option.

```sh
MCP_GUARD_ENABLED=true make dev adapter=envoy images=local action=up
MCP_GUARD_ENABLED=true make dev adapter=envoy images=pull action=up
make dev action=down
```

Docker Compose profiles are additive, not mutually exclusive. The launcher ignores
inherited `COMPOSE_PROFILES` (including dotenv values), disallows extra `up` service
arguments and refuses to start if containers from the other flavor still exist in
this Compose project, including stopped containers. Run `down` before switching.
The check and start are not a distributed lock: serialize lifecycle commands for
this local project. Direct Compose commands can bypass the launcher and explicitly
activate both profiles; that is outside this single-flavor local workflow.

Set `SHADI_VERIFIER_CONFIG_DIR` to a directory containing `config.json`, `ca.crt`,
`server.crt` and `server.key`. Configuration binds each verified host certificate URI
SAN to its MAS/source and permitted peers. Mount trusted host credentials separately,
outside worker reach. Hosts communicate directly over SLIM; this Compose API joins no
SLIM network. The local API port is loopback-only by default; remote hosts need an
explicitly provisioned private network/listener. No external receiver gate is provided.

The SHADi adapter requires `ENFORCEMENT_FAILURE_POSTURE=fail_closed`; only explicit CF
allow permits sending. Envoy also supports explicit `fail_open`. On an HTTP CF failure
its closed posture emits a local `403`. Both Envoy postures record the configured posture
and a classified CF trigger in the audit record.
Local metadata errors and peer-binding mismatches always deny, including under `fail_open`;
they record `local_validation` rather than a CF outage.

Start CF independently and prepare the local environment (paths below are relative
to the repository root):

```bash
cp -f deployments/compose/enforcement-proxy-runtime/integration.env.sample deployments/compose/enforcement-proxy-runtime/integration.env
# Configure DB_PASSWORD, CF/audit settings and the selected adapter's settings.
```

For AgentBridge, prepare the identity/route configuration directory, API certificates
and trusted sender hosts, then:

```bash
make dev adapter=shadi action=config
make dev adapter=shadi action=up
```

For Envoy, additionally create the route specification using real MAS and agent IDs:

```bash
cp -f deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml
# Edit the local route specification.
make dev adapter=envoy action=config
make dev adapter=envoy action=up
```

`SIDECAR_SPEC=/absolute/path/to/spec.yaml` overrides the validated and mounted Envoy
specification. AgentBridge does not require this file or the Envoy/Wasm installers.

### HTTP peer binding

Each mediated route now requires `upstream_cluster` and, normally, `source_uri_san`:

```yaml
upstream_cluster: destination-service
source_uri_san: spiffe://example.org/agents/source
```

Envoy must validate the client's certificate against the deployment's trusted CA. Configure
the TLS listener with a trusted validation context and `require_client_certificate: true`.
Set both `disable_stateless_session_resumption: true` and
`disable_stateful_session_resumption: true` on its `DownstreamTlsContext`.
Envoy reports client certificate validation as false for resumed sessions; the
strict binding gate rejects those sessions. The operator applies this setting to
its workload-scoped inbound TLS chains and checks the active configuration.
This requires a full client-certificate handshake for each new TLS connection;
it does not relax certificate or SAN validation.
The filter checks certificate presence, successful validation and an exact URI SAN match;
`x-forwarded-client-cert` and other caller headers are not identity inputs. The operator maps
this authenticated source and the selected cluster to the route's CF agent IDs.

Keep the Go mediation filter immediately before the router, after any routing mutations.
Use direct named clusters for this profile; later filters that clear routing, internal redirects,
mirroring or alternate destination selection are outside its supported binding. Configure each
cluster's endpoints and upstream TLS trust/SAN validation for its destination workload. A matched
cluster name alone is not an upstream certificate or proof of network isolation.

The shipped Compose listener is plaintext, so its sample explicitly sets
`allow_insecure_local: true` instead of `source_uri_san`. This opts out of source authentication
only; cluster validation remains mandatory. Do not use that exception for production identity
claims. Existing local specs must add these binding fields; they are not silently grandfathered.
Existing `item_kind: http` must also migrate to `tool_call` or `l9_message`.

The opt-in test uses real Envoy 1.38 TLS and routing with temporary certificates, a CF fixture,
and an independently counted HTTP upstream. Build the sidecar installer, then run:

```bash
cd backend
ENVOY_PEER_BINDING_IMAGE=ioc-enforcement-sidecar:dev go test -run TestEnvoyPeerBindingIntegration -v -count=1 -timeout=90s ./cmd/ioc-sidecar-core
```

It verifies missing/wrong certificate identity and wrong routed cluster make zero CF/upstream
calls, even under `fail_open`, while a valid binding reaches both. This is not production CF/CE,
durable journal or Kubernetes qualification. Envoy's
[TLS validation requirements](https://www.envoyproxy.io/docs/envoy/v1.38.0/intro/arch_overview/security/ssl)
and [request routing lifecycle](https://www.envoyproxy.io/docs/envoy/v1.38.0/intro/life_of_a_request)
define the deployment prerequisites.

### Building runtime images

The command uses the configured or already-built `MEDIATION_CORE_IMAGE` and
`SIDECAR_IMAGE` or `SHADI_VERIFIER_IMAGE` for the selected profile. To build the selected
images as part of startup, use the default `build=true`; `action=build` prepares images without startup
(a local build, or a download when `images=pull`).
The builds consume the exact CF Go-contract version pinned in this repository's
Go modules; they do not copy or compile a sibling `ioc-scale-cfn-svc` checkout.
Because that module is private and not served by `proxy.golang.org`, provide a GitHub token as a
BuildKit secret for the build only; it is not included in either image or passed to a runtime
container. Set `GITHUB_TOKEN` in the gitignored local `integration.env` (or export it for one
command) with read access to `ioc-scale-cfn-svc`:

```bash
# integration.env: GITHUB_TOKEN=<token-with-read-access>
make dev adapter=shadi action=up
```

In local mode, `build=true` builds the explorer image as well as the selected runtime images. With `build=false`,
provide existing images through the image settings or build them first; missing local images are not pulled implicitly.
`images=pull` explicitly acquires published enforcement images and starts Compose with `--no-build`, regardless of
the build flag. See [image selection](images.md) for registry/tags and full-reference precedence. The browser calls
same-origin `/api`; frontend Nginx forwards reads and settings PATCH to the mediation core.
The explorer does not receive CF or database credentials.

CI is configured to publish the private mediation-core, SHADi authorization, SHADi host and sidecar
installer images to GHCR after merging to `main`. Until the new image is published,
build locally. Authenticate to `ghcr.io` and choose a matching published tag when available:

```bash
make dev adapter=envoy images=pull
# Pin the selected filter with the CF deployment's selector:
ENFORCEMENT_SIDECAR_TAG=<published-tag> make dev adapter=envoy images=pull
```

Run `make dev action=down` before changing flavors. It selects all
profiles for cleanup, stops the project's shared services and adapter containers,
and preserves named data volumes; extra volume-deletion arguments are rejected. External CF/SLIM deployments remain
untouched. No flavor or sidecar specification is required for `down`.
Use `make dev adapter=shadi action=config` (or `envoy`)
to inspect the selected graph offline without starting containers.

```bash
make dev action=down
make dev adapter=shadi action=up
```

The Envoy profile mediates only routes in the local `sidecar-spec.yaml`; every other path bypasses
mediation. This follows the `ioc-proxy` sidecar pattern: Envoy supplies direction and the filter reads
the deployment-owned spec at `/etc/sidecar/sidecar-spec.yaml`. The current local CF image serves
plaintext gRPC, so `CF_ENFORCEMENT_ALLOW_PLAINTEXT=true` is explicit in the sample only for that
development setup; TLS stays the client default. The Envoy filter sends registered transport metadata alongside the four CF references —
MAS ID, source-agent ID, destination-agent ID and trace ID — and sends each final record to
`AUDIT_JOURNAL_ADDRESS`. The mediation-core owns the PostgreSQL write; captured body data is
redacted/truncated before the sidecar sends it. The sidecar puts final records in an in-memory,
bounded queue (`AUDIT_JOURNAL_QUEUE_CAPACITY`, default `256`) and retries delivery in the
background using `AUDIT_JOURNAL_RPC_TIMEOUT` (default `2s`). Journal delivery never gates an
enforcement decision: if the queue fills or a configuration is destroyed, the record is dropped and
counted in Envoy's `ioc.audit_journal_dropped_total` stat; delivery failures increment
`ioc.audit_journal_delivery_failures_total` and queue depth is exposed as
`ioc.audit_journal_queue_depth`. Configured capacity is exposed as
`ioc.audit_journal_queue_capacity`. The SHADi API exposes the four signals on its private
mTLS `/metrics` endpoint as
`ioc_shadi_audit_{dropped_total,delivery_failures_total,queue_depth,queue_capacity}`.

Treat any increase in the drop counter as an incident. Warn when delivery failures increase in a
five-minute window or queue depth remains at least 80% of capacity for five minutes. Size
`AUDIT_JOURNAL_QUEUE_CAPACITY` to at least
`ceil(peak final records/second × tolerated mediation-core outage seconds × 1.25)` and validate the
expected burst. The default `256` is for development, not a production availability guarantee.
The mediation-core does not expire records automatically; the deployment owns PostgreSQL retention,
backup, deletion and legal hold. See the [request-log guarantee](../docs/specs/request-log.md#operational-guarantee).

The journal is mTLS by default. The sidecar must provide
`AUDIT_JOURNAL_TLS_CA_FILE`, `AUDIT_JOURNAL_TLS_CERT_FILE`, and
`AUDIT_JOURNAL_TLS_KEY_FILE`, and `AUDIT_JOURNAL_TLS_SERVER_NAME`; the mediation-core requires its corresponding
`BFF_GRPC_TLS_*` files and a comma-separated `BFF_GRPC_AUDIT_WRITER_IDENTITIES`
allow-list of workload URI SANs. The mediation-core accepts `AppendAuditRecord` only
from a certificate chained to its journal CA whose URI SAN is allowed. The sample
uses the deliberately explicit paired `*_ALLOW_INSECURE_LOCAL=true` flags solely
for its local, plaintext Compose network. Never use those flags in a deployed
environment.

## Deployment targets

The Helm chart selects `adapter=envoy|shadi`, sharing mediation-core, PostgreSQL and optional
Explorer UI. CF/OXP and trusted application hosts remain external. SHADi installs the private
Go verifier, not the application hosts or a SLIM relay; see the chart README for mTLS inputs.
Explicit Kubernetes packaging and optional scoped Istio adoption are available in the
same chart. `operator.enabled=true` selects the operator; `runtime.enabled=false`
can omit the runtime stack. Production qualification remains open. AgentBridge deployment
uses trusted sender hosts configured with an external verifier API; its Compose profile
provides that API and the shared audit Explorer. It does not repoint application traffic.
Supervisor and Cilium packaging remain targets. The optional scoped MCP ingress
guard is packaged for Compose and the colocated Envoy Helm application; it is
enabled automatically by both NOA demos. It installs no host propagator or
DaemonSet. Full distributed trace export is not part of this stack.

The runtime pins Envoy `contrib-v1.38.0`; build the Go plugin against the matching ABI/toolchain.
Rust Wasm is installed separately. Source compilation and an Envoy config check do not prove a
live CF or SLIM integration. See [architecture evidence](../docs/architecture.md#progress-against-architecture)
and the [E2E guide](../scripts/README.md#envoy-composition-e2e).

## Coverage and evidence

For Envoy, only configured visible HTTP routes are mediated. AgentBridge covers configured
[A2A sender authorization](../docs/specs/shadi-verifier.md) and experimental
[native MCP tools/call authorization](../crates/ioc-slim-mcp-host/README.md).
It provides no external receiver gate or governed LLM leg. The standalone SHADi
runtime installs only the verifier; applications and trusted hosts remain external.
Opaque application HTTPS and unmatched paths
are outside the claim. Set Envoy route `item_kind` to `tool_call` or `l9_message` according to the
governed route; the sample uses `tool_call`. Existing local specs containing `item_kind: http`
must be updated before startup, because that value is now rejected. Classification is configured,
not inferred from payload content. Envoy validates configured CF peer IDs against the
authenticated source certificate and selected destination cluster as described above.

The journal is best effort for allow and block. Expected records and zero observed drops are
controlled-test requirements, not guarantees across crashes. Paired plaintext settings are a local
exception; production needs configured trust roots, certificates and authorized writer identities.


## Local deployment validation (2026-10-26)

The local-image run used an isolated Minikube profile, `ioc-deployments-20261026`,
and disposable Compose projects. It exercised the public local launchers and
the current inline operator chart:

- All nine deployment Dockerfiles built for `linux/arm64`; caching was allowed.
- Both Compose adapters passed startup/repeated startup, frontend settings and
  ALLOW/BLOCK/CF-unavailable checks, preserving PostgreSQL across repeated startup.
- Both Minikube runtimes passed frontend settings, journal mTLS, persisted audit
  records, NONE-mode suppression, retained rows and delivery after core restart.
  SHADi used the verifier API here; host-to-host SLIM was checked separately in Compose.
- The optional local operator adopted an Istio workload and reached all binding
  conditions. ALLOW, BLOCK and CF unavailable matched independent application
  counts; four proxy traces each had a persisted journal record. Hash-authorized
  de-adoption restored owned template fields and removed managed Istio resources.
- Offline checks passed 173 chart cases and 355 Python tests (354 passed, one skip).

CF was a contract fixture, not real CF/CE/OXP. Local evidence is under
`integration-results/deployments-20261026/`; it is not a checked-in fixture or a
repeatable public demo command. The operator no-header request returned 200, but
trace continuity between its upstream echo and audit reference was not established.
AMD64 execution, live release migration and CRD retention after uninstall were
not tested. Registry metadata checks do not qualify published-image execution.
Use the [NOA validation guide](../demos/mini-kube/noa/docs/validation.md)
for real-platform evidence and remaining demo checks.

### Persistence follow-up (2026-10-26)

NOA Minikube now forwards `AUDIT_PERSISTENCE_MODE` to mediation-core for both
adapters. Launcher-rendering regressions cover all four modes and absent/empty
defaults; live NOA settings/restart qualification remains in the demo checklist.

The runtime chart's PostgreSQL PVC now has Helm's `keep` policy. A disposable
Minikube release started with the former policy, upgraded to this chart, then
passed public `minikube-down`, reinstall and explicit purge. The PVC UID and a
stored SQL marker survived ordinary uninstall/reinstall; the database Secret
was retained. `KUBERNETES_PURGE=true` removed the test PVC, Secrets and namespace.
Existing installations need an upgrade before uninstall to record the policy.
Evidence is under `integration-results/deployments-20261026/docs-alignment/`.
The follow-up Python suite passed 358 tests (357 passed, one skip).

## Secure Kubernetes journal lifecycle (2026-10-29)

The [secure-journal qualification](../demos/mini-kube/noa/docs/validation.md)
now records real CF/CE/OXP NOA with mTLS journal credentials, all four writers,
leaf rotation, application/proxy/journal restarts and bounded outage recovery.
Deliberate capacity-2 saturation and a rollout with pending records demonstrate
the accepted drop/volatile-loss behavior rather than strengthen durability.
The shared chart itself also passed journal mTLS and versioned Secret rotation
with a non-root process and no DB/UI; that server-only `NONE` check is not CFN
audit-ingestion or production enforcement qualification. The shared chart already
requires mTLS; the local runtime Compose file retains its explicit plaintext exception.
Use the [shared runbook](helm/ioc-enforcement-proxy/README.md#journal-credential-rotation-and-restart)
for both explicit Deployments and the operator's referenced credentials.

## Composed Envoy acceptance

```sh
# GITHUB_TOKEN must have read access to the pinned private CF Go module.
python3 scripts/integration/composed_envoy_e2e.py --output integration-results/composed
```

This opt-in runner builds current-source images and starts a separate Docker network with random
loopback ports, Envoy contrib 1.38.0, the Go filter, Rust Proxy-Wasm extension, the actual mediation-core
journal RPC and a disposable PostgreSQL 17 database. It does not join or change an existing runtime.
The local plaintext peer/journal exceptions are explicit. Containers, temporary mounts and network
are removed even if an assertion fails; container logs remain in the output directory.

The CF endpoint is a **test fixture implementing the pinned published CF Go contract**, with
configured allow/block and gRPC `Unavailable` responses. It does not run production CF, CEs,
policy orchestration or context evaluation. Acceptance checks:

- Inbound and outbound allow each reach the separately counted upstream once with a Rust-injected
  traceparent; both listeners increment the Wasm injection metric.
- CF block and fail-closed CF outage return 403 with zero additional upstream invocations.
- Connected upstream reset and timeout produce local 503/504 responses with `attempted`
  invocation evidence; a real upstream 503 response produces `completed`. Each reaches the
  independent upstream handler once.
- The seven calls yield exactly seven distinct final records through mediation-core RPC and PostgreSQL,
  with expected references, route, disposition, applied outcome, upstream state and degradation
  reason. There is no fabricated CF identity/reason.
- Envoy's journal drop and delivery-failure counters remain zero, and queue depth is zero after
  delivery. A quiescence observation rechecks counts and records for late calls or duplicates.

`evidence.json` records image IDs, independent counters, per-case HTTP latency and journal metrics;
`records.json` and `envoy-stats.json` retain the controlled-run evidence. Each latency is one observed
HTTP round trip, not a percentile, benchmark or agreed production SLO. Zero observed loss in this
small controlled run does not strengthen the journal's best-effort durability contract. Production
CF/CE behavior, workload mTLS, crash loss and Kubernetes adoption require separate qualification.
`--skip-build` is available for explicitly prebuilt images; it does not establish source freshness.
