# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** the reproducible backend builder and opt-in local enforcement runtime Compose are present.
> An explicit Kubernetes/Envoy Helm chart is available; see the acceptance and adoption boundaries below.

## Explicit Kubernetes / Envoy

The [Helm chart](helm/ioc-enforcement-proxy/README.md) packages explicit Envoy deployments,
optional same-pod application containers, Go/Wasm init containers, the mTLS controller journal
and PostgreSQL/PVC. It follows the sibling `ioc-proxy` Helm conventions without its operator,
CRDs or injection. The package requires a configured TLS CF endpoint and contains no CF fixture.
Run `make helm-lint` and follow the chart's install and qualification guide. The `9xf.3` manifest
increment may use a disclosed external contract fake; December release qualification remains open
until the ADR 0035 production CF/CE evidence is recorded for `58t.7` and `vpf`.

## SHADi authorization image

[`docker/Dockerfile.ioc-shadi-verifier`](docker/Dockerfile.ioc-shadi-verifier) builds the
Go HTTPS/mTLS authorization adapter and runs it as non-root.
From the repository root, export `GITHUB_TOKEN` with read access to the CF module,
then run `make shadi-verifier-image` and `make shadi-verifier-image-test`. The token is
supplied only as a BuildKit secret. No image is published by these commands.

Use [`../backend/.env.sample`](../backend/.env.sample) for configuration and mount
the operator's identity/route configuration and mTLS files read-only. The CF endpoint
and audit controller must be reachable from the container network. Trusted Rust hosts
own SLIM connections and call this API before sending; the Go service is not in the
SLIM message path. See the [sender contract](../docs/specs/shadi-verifier.md) and
[shared demo setup](../demos/shared/README.md) for the host/configuration example.
This image does not provision hosts or external services. Native MCP relay enforcement
is retired; demo MCP and LLM functionality is outside sender authorization coverage.
Accepted [ADR 0035](../docs/decisions/0035-proposed-delivery-sequencing.md) prioritizes AgentBridge
and explicit Kubernetes/Envoy manifests (`9xf.3`). Automatic injection and the supervisor are
deferred; neither gates December delivery. The existing Compose runtime does not by itself
establish Kubernetes qualification.

## Enforcement runtime Compose (opt-in)

[`compose/enforcement-proxy-runtime/compose.yaml`](compose/enforcement-proxy-runtime/compose.yaml)
provides two selectable adapter profiles, matching the two delivery flavors in
[ADR 0035](../docs/decisions/0035-proposed-delivery-sequencing.md). PostgreSQL and the
controller (audit journal and read-only BFF) are shared, and the React explorer is exposed
at `http://127.0.0.1:${FRONTEND_PORT:-5175}`. CF and SLIM remain external;
Compose does not create, configure or simulate CF, MAS identities or Cognition Engines.

| Selection | Services started |
|---|---|
| `RUNTIME_FLAVOR=agentbridge` | PostgreSQL, controller, explorer UI, SHADi authorization API (trusted hosts are external) |
| `RUNTIME_FLAVOR=envoy` | PostgreSQL, controller, explorer UI, Go filter installer, Rust traceparent installer, Envoy, HTTP test upstream |
| Raw Compose without a profile | PostgreSQL, controller and explorer UI only; no enforcement adapter |

Use the launcher/Make targets below. `up` and `config` require **one explicit**
`RUNTIME_FLAVOR=envoy` or `RUNTIME_FLAVOR=agentbridge` in `integration.env` or the shell.
An explicitly set shell value takes precedence (an empty value is rejected). Use a literal
value; the launcher does not evaluate expressions in this setting. The sample selects
AgentBridge, so after configuring it, `make enforcement-proxy-runtime-up` is sufficient.
AgentBridge remains the
lead product flavor; the local launcher deliberately has no implicit selection.
The profile name is preserved; its implementation is now the sender authorization API.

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
RUNTIME_FLAVOR=agentbridge make enforcement-proxy-runtime-config
RUNTIME_FLAVOR=agentbridge make enforcement-proxy-runtime-up
```

For Envoy, additionally create the route specification using real MAS and agent IDs:

```bash
cp -f deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml
# Edit the local route specification.
RUNTIME_FLAVOR=envoy make enforcement-proxy-runtime-config
RUNTIME_FLAVOR=envoy make enforcement-proxy-runtime-up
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
ENVOY_PEER_BINDING_IMAGE=ioc-sidecar-core:dev go test -run TestEnvoyPeerBindingIntegration -v -count=1 -timeout=90s ./cmd/ioc-sidecar-core
```

It verifies missing/wrong certificate identity and wrong routed cluster make zero CF/upstream
calls, even under `fail_open`, while a valid binding reaches both. This is not production CF/CE,
durable journal or Kubernetes qualification. Envoy's
[TLS validation requirements](https://www.envoyproxy.io/docs/envoy/v1.38.0/intro/arch_overview/security/ssl)
and [request routing lifecycle](https://www.envoyproxy.io/docs/envoy/v1.38.0/intro/life_of_a_request)
define the deployment prerequisites.

### Building runtime images

The command uses the configured or already-built `CONTROLLER_IMAGE` and
`SIDECAR_IMAGE` or `SHADI_VERIFIER_IMAGE` for the selected profile. To build the selected
images as part of startup, opt in explicitly.
The builds consume the exact CF Go-contract version pinned in this repository's
Go modules; they do not copy or compile a sibling `ioc-scale-cfn-svc` checkout.
Because that module is private and not served by `proxy.golang.org`, provide a GitHub token as a
BuildKit secret for the build only; it is not included in either image or passed to a runtime
container. Set `GITHUB_TOKEN` in the gitignored local `integration.env` (or export it for one
command) with read access to `ioc-scale-cfn-svc`:

```bash
# integration.env: GITHUB_TOKEN=<token-with-read-access>
RUNTIME_FLAVOR=agentbridge RUNTIME_BUILD=1 make enforcement-proxy-runtime-up
```

`RUNTIME_BUILD=1` builds the explorer image as well as the selected runtime images. Without it,
build `ioc-enforcement-proxy-ui:dev` first with `make frontend-image` or set `FRONTEND_IMAGE` to an
available image. The browser calls the loopback-published controller BFF directly; CORS is enabled
for its read-only routes. The explorer does not receive CF or database credentials.

CI is configured to publish the private controller, SHADi authorization and sidecar
installer images to GHCR after merging to `main`. Until the new image is published,
build locally. Authenticate to `ghcr.io` and choose a matching published tag when available:

```bash
CONTROLLER_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-controller:latest
SIDECAR_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-sidecar:latest
SHADI_VERIFIER_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-shadi-verifier:latest
```

Run `make enforcement-proxy-runtime-down` before changing flavors. It selects all
profiles for cleanup, stops the project's shared services and adapter containers,
and preserves named data volumes by default. External CF/SLIM deployments remain
untouched. No flavor or sidecar specification is required for `down`.
Use `RUNTIME_FLAVOR=agentbridge make enforcement-proxy-runtime-config` (or `envoy`)
to inspect the selected graph offline without starting containers.

```bash
make enforcement-proxy-runtime-down
RUNTIME_FLAVOR=agentbridge make enforcement-proxy-runtime-up
```

The Envoy profile mediates only routes in the local `sidecar-spec.yaml`; every other path bypasses
mediation. This follows the `ioc-proxy` sidecar pattern: Envoy supplies direction and the filter reads
the deployment-owned spec at `/etc/sidecar/sidecar-spec.yaml`. The current local CF image serves
plaintext gRPC, so `CF_ENFORCEMENT_ALLOW_PLAINTEXT=true` is explicit in the sample only for that
development setup; TLS stays the client default. The Envoy filter sends registered transport metadata alongside the four CF references —
MAS ID, source-agent ID, destination-agent ID and trace ID — and sends each final record to
`AUDIT_JOURNAL_ADDRESS`. The controller owns the PostgreSQL write; captured body data is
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
`ceil(peak final records/second × tolerated controller outage seconds × 1.25)` and validate the
expected burst. The default `256` is for development, not a production availability guarantee.
The controller does not expire records automatically; the deployment owns PostgreSQL retention,
backup, deletion and legal hold. See the [request-log guarantee](../docs/specs/request-log.md#operational-guarantee).

The journal is mTLS by default. The sidecar must provide
`AUDIT_JOURNAL_TLS_CA_FILE`, `AUDIT_JOURNAL_TLS_CERT_FILE`, and
`AUDIT_JOURNAL_TLS_KEY_FILE`, and `AUDIT_JOURNAL_TLS_SERVER_NAME`; the controller requires its corresponding
`BFF_GRPC_TLS_*` files and a comma-separated `BFF_GRPC_AUDIT_WRITER_IDENTITIES`
allow-list of workload URI SANs. The controller accepts `AppendAuditRecord` only
from a certificate chained to its journal CA whose URI SAN is allowed. The sample
uses the deliberately explicit paired `*_ALLOW_INSECURE_LOCAL=true` flags solely
for its local, plaintext Compose network. Never use those flags in a deployed
environment.

## Deployment targets

Explicit Kubernetes packaging is available through the linked Helm chart. Kubernetes
operator/injection and production qualification remain separate work. AgentBridge deployment
uses trusted sender hosts configured with an external verifier API; its Compose profile
provides that API and the shared audit Explorer. It is not controller-transparent routing.
Supervisor and Cilium packaging remain targets. No eBPF loader or propagator DaemonSet is
planned. Full distributed trace export is not part of this stack.

The runtime pins Envoy `contrib-v1.38.0`; build the Go plugin against the matching ABI/toolchain.
Rust Wasm is installed separately. Source compilation and an Envoy config check do not prove a
live CF or SLIM integration. See [architecture evidence](../docs/architecture.md#progress-against-architecture)
and the [E2E guide](../scripts/README.md#envoy-composition-e2e).

## Coverage and evidence

For Envoy, only configured visible HTTP routes are mediated. AgentBridge covers configured
[A2A sender authorization](../docs/specs/shadi-verifier.md), not receiver authorization,
MCP or agent-to-LLM HTTPS. Opaque application HTTPS and unmatched paths
are outside the claim. Set Envoy route `item_kind` to `tool_call` or `l9_message` according to the
governed route; the sample uses `tool_call`. Existing local specs containing `item_kind: http`
must be updated before startup, because that value is now rejected. Classification is configured,
not inferred from payload content. The operator binds CF peer IDs to the authenticated
source certificate and selected destination cluster as described above.

The journal is best effort for allow and block. Expected records and zero observed drops are
controlled-test requirements, not guarantees across crashes. Paired plaintext settings are a local
exception; production needs configured trust roots, certificates and authorized writer identities.


## Composed Envoy acceptance

```sh
# GITHUB_TOKEN must have read access to the pinned private CF Go module.
python3 scripts/integration/composed_envoy_e2e.py --output integration-results/composed
```

This opt-in runner builds current-source images and starts a separate Docker network with random
loopback ports, Envoy contrib 1.38.0, the Go filter, Rust Proxy-Wasm extension, the actual controller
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
- The seven calls yield exactly seven distinct final records through controller RPC and PostgreSQL,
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
