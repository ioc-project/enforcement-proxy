<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC Enforcement Proxy deployment packaging

For generic MAS setup, start with the [setup CLI](../cli/README.md). It uses
published images and bundled resources for Envoy, SHADi or OpenShell on Docker
Compose or Kubernetes, with optional managed CF/SCOPE and CE deployment. Supply
your native application workloads and adapter prerequisites. The recipes below
are the repository-owned deployment components and direct development entry points.

One installation controller generates adapter setup from declared canonical IDs
and existing supported application connections. No deployment input contains
handwritten Envoy routes, SidecarSpec or SHADi host lists.

**Release scope:** [ADR 0045](../docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md)
selects Sidecar and OpenShell for December; SHADi and its reconciliation follow in a later release.
The implemented setup below does not imply release qualification.

Native hostile-agent containment now additionally requires the [node guard and derivative proxy](node-guard/README.md).
Missing node proof or an unqualified proxy instance leaves application network exits closed.
Its isolated kernel evidence is separate from live Kubernetes release qualification.

## Automatic setup

[Identity and installation environment templates](compose/enforcement-proxy-runtime/README.md) cover
Docker Envoy, SHADi and OpenShell. The backend compiles private setup from the existing native
Compose context, owner identities and installation environment; persistent
supervisor state supports multiple enrolled projects. IDs are opaque, owner-supplied
MAS/agent/MCP/provider values. `workspace` is fixed to `default`; exact local
references select resources without CFN display-name joins or registry reads.
Atomically replace authoritative inputs; invalid reads never imply removal.

## Published releases and local environments

- [Standalone Compose](compose/enforcement-proxy-runtime/compose.yaml) contains
  reusable generated-only adapter components and installers. `RUNTIME_ENV` selects protected installation policy, including
  `RUNTIME_ADAPTER` and `RUNTIME_IDENTITY_FILE`. Native application Compose files
  supply supported connection and IPC/executor settings.
- [Helm](helm/ioc-enforcement-proxy/README.md) installs the canonical controller and
  direct CFN audit delivery. `operator.identities` creates protected
  canonical identity ConfigMaps; the controller owns per-MAS runtime resources.
- [Minikube](local/minikube/README.md) has independent local values. Compose env files
  do not configure Helm or Kubernetes.

[Image selection](images.md) defines local versus published acquisition. Release
artifacts must select qualified immutable images. Envoy/Istio keeps its Go/Wasm ABI
release bundle and existing mesh trust. Native SHADi needs its own compatible host,
native MCP and verifier images; it does not require Istio or an Envoy release.

## Build and release entry points

The canonical operator Dockerfile has `runtime` for Kubernetes and `docker-runtime`
for Docker. Both compile the dedicated `ioc-shadi-identity` executable from this checkout
using the pinned upstream identity implementation and include its native runtime. Neither requires a separately built/published SHADi
host image. The Docker target additionally bundles Docker CLI/Compose from fixed
`docker:29.5.2-cli` (Compose v5.1.4). Its build verifies `config --no-env-resolution`,
required to retain native file references without copying owner env-file values.
CI builds both operator targets and `shadi-runtime` on the same native builder per
architecture. The host extends the helper build's compiled dependencies, so it is built
once per architecture. Integration jobs depend only on the required amd64 image group;
arm64, NOA demo UI and kernel-guard checks remain mandatory publication gates in parallel. Envoy and SHADi integration jobs load exact-commit images
from artifacts of the same workflow run, including shared application fixtures;
missing artifacts fail the job. Local integration commands still build by default.
Rust dependency outputs stay in cacheable image layers so fresh runners can reuse them.

Private Go module access is a BuildKit secret, never a runtime environment value.
No credential service, registry-discovery service, broker or database is added by
automatic setup.

## Enforcement runtime Compose (opt-in)

Copy [integration.env.sample](compose/enforcement-proxy-runtime/integration.env.sample)
beside the canonical identity artifact. Set `RUNTIME_ENV` to that protected
installation env file; it owns adapter, identity path and image policy. The launcher
captures the native Compose context and the backend compiles private setup. No
owner-authored setup JSON or static adapter route files are required. Each adopted application project layers its existing Compose file
with the reusable runtime component recipe. The final generated override supplies
immutable complete config, protected IDs and credentials.

The launcher uses the [controller component](compose/enforcement-proxy-runtime/compose.yaml)
on Linux and Docker Desktop. It derives read-only input mounts and socket access, and stores
generated enrollment, credentials and control state on a native persistent Docker volume.
The host keeps a private locator; no host Go/Cargo toolchain or separate controller setup is required.
Generated runtime binds use the exact daemon-native volume mountpoint. The exclusive lock, epoch,
signer and generation inventory survive restarts. Workloads receive only their own
read-only credential/control mounts; the signing key never enters a runtime mount.

## Kubernetes runtime control

Protected identity ConfigMaps select scoped Deployments. Trusted SHADi hosts are
injected sidecars with private IPC, per-Pod mTLS credentials and a shared logical
DID for replicas of the same declared member. A pinned waiting initializer receives
its exact Pod's bounded credential archive through the existing Kubernetes exec
API; credentials are absent from command arguments and logs. Controller-only
receipts bind Pod UID, owner UID and generation. Host and verifier API tokens are
projected only into trusted containers with exact binding read access, never into
an application container. Verifier registries contain the current physical host
certificates and are replaced while old admissions are revoked.

The controller verifies actual owner/Pod/endpoint/configuration receipts before
activation. Runtime gates expire after at most 30 seconds without fresh complete
observation. Removing an identity keeps a quiescent guard; it does not authorize
application data deletion or a bypass path. Supported coverage is explicit;
SHADi provider/LLM traffic remains direct and appears as unsupported coverage.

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

The controller-generated Compose gateway uses HTTPS with required client certificates.
Its planner assigns each source a URI SAN and projects `HTTP_CA_FILE`, `HTTP_CERT_FILE`
and `HTTP_KEY_FILE` into that workload. Upstream TLS follows the declared application
URL; an HTTP destination remains plaintext beyond the gateway.

The generated Compose listener also disables both forms of session resumption. An
isolated Envoy 1.38 regression exercised TLS 1.2 and 1.3 with client certificates:
without these settings resumed requests were denied by strict peer binding; with
them separate connections used fresh handshakes and reached the decision and upstream
fixtures. This test does not qualify a production deployment.

Explicit local fixtures can use `allow_insecure_local: true` instead of `source_uri_san`.
That exception opts out of source authentication only; cluster validation remains mandatory.
It is not the generated Compose default or production identity evidence. Existing local specs
must supply these binding fields and use `tool_call` or `l9_message`, not `item_kind: http`.

The opt-in test uses real Envoy 1.38 TLS and routing with temporary certificates, a CF fixture,
and an independently counted HTTP upstream. Build the sidecar installer, then run:

```bash
cd backend
ENVOY_PEER_BINDING_IMAGE=ioc-enforcement-sidecar:dev go test -run TestEnvoyPeerBindingIntegration -v -count=1 -timeout=90s ./cmd/ioc-sidecar-core/tests
```

It verifies missing/wrong certificate identity and wrong routed cluster make zero CF/upstream
calls, even under `fail_open`, while a valid binding reaches both. This is not production CF/CE,
durable journal or Kubernetes qualification. Envoy's
[TLS validation requirements](https://www.envoyproxy.io/docs/envoy/v1.38.0/intro/arch_overview/security/ssl)
and [request routing lifecycle](https://www.envoyproxy.io/docs/envoy/v1.38.0/intro/life_of_a_request)
define the deployment prerequisites.


## Coverage and evidence

Offline Compose configuration, Helm rendering and unit tests establish schema and
packaging compatibility. They do not qualify a live cluster, real CF/CE semantics,
Go/Envoy ABI, transport trust or the ADR 0044 failure matrix. The dated runs below
record the earlier explicit-runtime generation; they do not qualify automatic
setup added after those runs.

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

### Historical persistence follow-up (2026-10-26)

At that time NOA Minikube forwarded `AUDIT_PERSISTENCE_MODE` to mediation-core for both
adapters. Launcher-rendering regressions covered all four modes and absent/empty
defaults; live settings/restart qualification was then pending. ADR 0047 subsequently
removed those modes, so they are not a current setup or qualification requirement.

The earlier runtime chart added Helm's `keep` policy to its PostgreSQL PVC. A disposable
Minikube release started with the former policy, upgraded to this chart, then
passed public `minikube-down`, reinstall and explicit purge. The PVC UID and a
stored SQL marker survived ordinary uninstall/reinstall; the database Secret
was retained. `KUBERNETES_PURGE=true` removed the test PVC, Secrets and namespace.
Existing installations need an upgrade before uninstall to record the policy.
Evidence is under `integration-results/deployments-20261026/docs-alignment/`.
The follow-up Python suite passed 358 tests (357 passed, one skip).

## Historical secure Kubernetes journal lifecycle (2026-10-29)

The [secure-journal qualification](../demos/mini-kube/noa/docs/validation.md)
recorded real CF/CE/OXP NOA with mTLS journal credentials, all four writers,
leaf rotation, application/proxy/journal restarts and bounded outage recovery.
Deliberate capacity-2 saturation and a rollout with pending records demonstrate
the accepted drop/volatile-loss behavior rather than strengthen durability.
The shared chart itself also passed journal mTLS and versioned Secret rotation
with a non-root process and no DB/UI; that server-only `NONE` check is not CFN
audit-ingestion or production enforcement qualification. That journal chart required
mTLS; its contemporary local runtime Compose file retained an explicit plaintext exception.
These results predate ADR 0047. The current chart removes the audit server, database and journal
credentials. Existing volumes must be retained or retired deliberately by their owner; no live
migration or volume deletion is performed by this source change.

## Composed Envoy acceptance

The required protocol integration harness provisions isolated Envoy/Go/Wasm adapters and a CFN contract fixture from this checkout:

```sh
python3 scripts/integration/composed_envoy_e2e.py
```

It uses a published-contract CF test double and independent upstream counters.
Both filter directions require exact spec checksums and bounded activation
leases. The test checks allow/block/CF failure and transport outcomes with exact
CFN-owned records read independently from the fixture. These disposable test assets are separate from the reusable
Compose deployment and never provide a production identity or policy fallback.

`make integration-shadi` similarly checks real SHADi/SLIM and generated credentials
through the production planner/materializer. Neither required suite needs an
active NOA demo. Real CF/CE and full deployment-controller acceptance remain
separate evidence. The [NOA demos](../demos/README.md) now consume the public automatic
setup workflow, with their own explicit provisioning and native platform inputs.

## SHADi host image

Local development builds the trusted host from [Dockerfile.ioc-shadi-host](docker/Dockerfile.ioc-shadi-host).
CI validates and publishes the equivalent `shadi-runtime` target from
[Dockerfile.ioc-operator](docker/Dockerfile.ioc-operator), reusing the operator helper's compiled
dependencies. Select its compatible immutable image for generated host components.
The operator uses `ioc-shadi-identity` and does not compile the host transport stack or
require a separately published host image. The pinned upstream identity library still
has native SLIM dependencies; separating the CLI does not remove those dependencies.
