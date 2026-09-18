# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** the reproducible backend builder and opt-in local enforcement runtime Compose are present.
> Cluster charts and flavor-specific manifests remain target architecture.

## AgentBridge image

[`docker/Dockerfile.ioc-agentbridge`](docker/Dockerfile.ioc-agentbridge) builds the
native A2A/SLIM runtime with cgo on Debian bookworm and runs it as non-root.
From the repository root, export `GITHUB_TOKEN` with read access to the CF module,
then run `make agentbridge-image` and `make agentbridge-image-test`. The token is
supplied only as a BuildKit secret. No image is published by these commands.

Use [`../backend/.env.sample`](../backend/.env.sample) for configuration and mount
the SLIM shared secret plus journal mTLS files read-only. The existing SLIM node,
CF endpoint and audit controller must be reachable from the container network.
See the [AgentBridge image definition](docker/Dockerfile.ioc-agentbridge) and
the environment sample above for the complete configuration.
This image does not start the demos or provision the external services.
Accepted [ADR 0035](../docs/decisions/0035-proposed-delivery-sequencing.md) prioritizes AgentBridge
and explicit Kubernetes/Envoy manifests (`9xf.3`). Automatic injection and the supervisor are
deferred; neither gates December delivery. The existing Compose runtime does not by itself
establish Kubernetes qualification.

## Enforcement runtime Compose (opt-in)

[`compose/enforcement-proxy-runtime/compose.yaml`](compose/enforcement-proxy-runtime/compose.yaml) starts the
complete local enforcement-proxy runtime: its PostgreSQL audit store, AuditRecord BFF with a
read-only HTTP surface and an internal gRPC journal receiver,
the Envoy Go filter installer, Rust traceparent Wasm installer, Envoy, and a deliberately small HTTP upstream used only to demonstrate
forwarding. It attaches Envoy to the Docker network containing the externally running CF endpoint; it
does **not** create, configure, or mock CF, MAS identities, or Cognition Engines.

The optional `agentbridge` profile adds the A2A/SLIM runtime, sharing the audit
controller and CF network. Configure its section in `integration.env.sample` and
start it with `docker compose -f compose/enforcement-proxy-runtime/compose.yaml --profile agentbridge up`.
SLIM remains external. The default HTTP stack does not start AgentBridge.

AgentBridge requires `SLIM_INGRESS_URL` and `SLIM_EGRESS_URL`; replace the old
`SLIM_URL` setting when upgrading. Each application subscribes through its own
connection. The Compose profile joins the external `SLIM_INGRESS_NETWORK` and
`SLIM_EGRESS_NETWORK` networks, which must be provisioned with the SLIM nodes.
Use separate nodes and networks for isolation: callers and the ingress node
belong only to ingress, destinations and the egress node only to egress, and
AgentBridge connects to both. Keep the egress node off host-published ports and
do not connect callers to the CF/controller networks as an alternate route.
Mount distinct source and destination secrets; callers must not receive the
destination secret. Two URLs alone do not enforce this topology or establish
non-bypassability. Validate direct access from the caller's actual network and
normal mediated allow/block paths before claiming isolation for a deployment.

Set `ENFORCEMENT_FAILURE_POSTURE` to `fail_closed` (the default) or explicitly to `fail_open`.
On a CF failure the closed posture emits a local `403`; both postures record the configured posture
and a classified CF trigger in the audit record.

Start the CF deployment independently. Then create the runtime environment and the deployment-owned
sidecar route specification. Populate the latter with the real MAS and agent IDs provisioned through
the CF management plane:

```bash
cp -f deployments/compose/enforcement-proxy-runtime/integration.env.sample compose/enforcement-proxy-runtime/integration.env
cp -f deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample compose/enforcement-proxy-runtime/sidecar-spec.yaml
# edit both local files
make enforcement-proxy-runtime-up
```

The command uses the configured or already-built `CONTROLLER_IMAGE` and
`SIDECAR_IMAGE`. To build those images as part of startup, opt in explicitly.
The builds consume the exact CF Go-contract version pinned in this repository's
Go modules; they do not copy or compile a sibling `ioc-scale-cfn-svc` checkout.
Because that module is private and not served by `proxy.golang.org`, provide a GitHub token as a
BuildKit secret for the build only; it is not included in either image or passed to a runtime
container. Set `GITHUB_TOKEN` in the gitignored local `integration.env` (or export it for one
command) with read access to `ioc-scale-cfn-svc`:

```bash
# integration.env: GITHUB_TOKEN=<token-with-read-access>
RUNTIME_BUILD=1 make enforcement-proxy-runtime-up
```

On `main`, CI publishes the private controller and sidecar installer images to GHCR. Authenticate
to `ghcr.io` before using them, then set these optional local overrides to a published date/SHA tag
or `latest`:

```bash
CONTROLLER_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-controller:latest
SIDECAR_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-sidecar:latest
```

Run `make enforcement-proxy-runtime-down` to stop only the proxy runtime containers,
preserving the external CF deployment. Use `make enforcement-proxy-runtime-config` to
render and inspect the Compose configuration without starting any containers.

The integration mediates only routes in the local `sidecar-spec.yaml`; every other path bypasses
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
`ioc.audit_journal_queue_depth`.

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

Kubernetes operator/injection and production charts are not implemented. AgentBridge deployment
is available through the optional Compose runtime profile; its verified steering form is caller
repointing, not controller-transparent routing. Supervisor and Cilium packaging remain targets. No eBPF loader or
propagator DaemonSet is planned. Full tracing and the explorer UI are not part of this Compose stack.

The runtime pins Envoy `contrib-v1.38.0`; build the Go plugin against the matching ABI/toolchain.
Rust Wasm is installed separately. Source compilation and an Envoy config check do not prove a
live CF or SLIM integration. See [architecture evidence](../docs/architecture.md#progress-against-architecture)
and the [E2E guide](../scripts/README.md#envoy-composition-e2e).

## Coverage and evidence

Only configured visible HTTP routes are mediated. Opaque application HTTPS and unmatched paths
are outside the claim. The sample's `item_kind: http` is legacy free text, not the accepted semantic
registry vocabulary; `-slj` tracks implementation/configuration alignment. Do not derive a CE
semantic item kind from that value before the contract is validated.

The journal is best effort for allow and block. Expected records and zero observed drops are
controlled-test requirements, not guarantees across crashes. Paired plaintext settings are a local
exception; production needs configured trust roots, certificates and authorized writer identities.
