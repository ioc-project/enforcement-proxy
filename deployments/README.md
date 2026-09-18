# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** the reproducible backend builder and opt-in local enforcement runtime Compose are present.
> Cluster charts and flavor-specific manifests remain target architecture.

## AgentBridge image

[`docker/Dockerfile.ioc-agentbridge`](docker/Dockerfile.ioc-agentbridge) builds the
native A2A/SLIMRPC and MCP/SLIM runtime with cgo on Debian bookworm and runs it as non-root.
From the repository root, export `GITHUB_TOKEN` with read access to the CF module,
then run `make agentbridge-image` and `make agentbridge-image-test`. The token is
supplied only as a BuildKit secret. No image is published by these commands.

Use [`../backend/.env.sample`](../backend/.env.sample) for configuration and mount
the SLIM shared secret plus journal mTLS files read-only. The existing SLIM node,
CF endpoint and audit controller must be reachable from the container network.
See the [AgentBridge image definition](docker/Dockerfile.ioc-agentbridge) and
the environment sample above for the complete configuration.
This image does not start the demos or provision the external services.
Select `AGENTBRIDGE_PROTOCOL=mcp` for the synchronous tools-only native MCP profile;
the default is `a2a`. See [MCP scope and verification](../docs/specs/mcp-mediation.md)
before connecting a server: resources, server callbacks and streaming are unsupported.
Accepted [ADR 0035](../docs/decisions/0035-proposed-delivery-sequencing.md) prioritizes AgentBridge
and explicit Kubernetes/Envoy manifests (`9xf.3`). Automatic injection and the supervisor are
deferred; neither gates December delivery. The existing Compose runtime does not by itself
establish Kubernetes qualification.

## Enforcement runtime Compose (opt-in)

[`compose/enforcement-proxy-runtime/compose.yaml`](compose/enforcement-proxy-runtime/compose.yaml)
provides two selectable adapter profiles, matching the two delivery flavors in
[ADR 0035](../docs/decisions/0035-proposed-delivery-sequencing.md). PostgreSQL and the
controller (audit journal and read-only BFF) are shared. CF and SLIM remain external;
Compose does not create, configure or simulate CF, MAS identities or Cognition Engines.

| Selection | Services started |
|---|---|
| `RUNTIME_FLAVOR=agentbridge` | PostgreSQL, controller, AgentBridge (SLIM) |
| `RUNTIME_FLAVOR=envoy` | PostgreSQL, controller, Go filter installer, Rust traceparent installer, Envoy, HTTP test upstream |
| Raw Compose without a profile | PostgreSQL and controller only; no enforcement adapter |

Use the launcher/Make targets below. `up` and `config` require **one explicit**
`RUNTIME_FLAVOR=envoy` or `RUNTIME_FLAVOR=agentbridge` in `integration.env` or the shell.
An explicitly set shell value takes precedence (an empty value is rejected). Use a literal
value; the launcher does not evaluate expressions in this setting. The sample selects
AgentBridge, so after configuring it, `make enforcement-proxy-runtime-up` is sufficient.
AgentBridge remains the
lead product flavor; the local launcher deliberately has no implicit selection.
`AGENTBRIDGE_PROTOCOL=a2a|mcp` selects the protocol *within* the AgentBridge flavor.

Docker Compose profiles are additive, not mutually exclusive. The launcher ignores
inherited `COMPOSE_PROFILES` (including dotenv values), disallows extra `up` service
arguments and refuses to start if containers from the other flavor still exist in
this Compose project, including stopped containers. Run `down` before switching.
The check and start are not a distributed lock: serialize lifecycle commands for
this local project. Direct Compose commands can bypass the launcher and explicitly
activate both profiles; that is outside this single-flavor local workflow.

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
On an HTTP CF failure the closed posture emits a local `403`; MCP returns a JSON-RPC error.
Both postures record the configured posture
and a classified CF trigger in the audit record.

Start CF independently and prepare the local environment (paths below are relative
to the repository root):

```bash
cp -f deployments/compose/enforcement-proxy-runtime/integration.env.sample deployments/compose/enforcement-proxy-runtime/integration.env
# Configure DB_PASSWORD, CF/audit settings and the selected adapter's settings.
```

For AgentBridge, configure the fixed route, separate SLIM networks/endpoints and
mounted credentials, then:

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

The command uses the configured or already-built `CONTROLLER_IMAGE` and
`SIDECAR_IMAGE` or `AGENTBRIDGE_IMAGE` for the selected profile. To build the selected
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

On `main`, CI publishes the private controller, AgentBridge and sidecar installer images to GHCR. Authenticate
to `ghcr.io` before using them, then set these optional local overrides to a published date/SHA tag
or `latest`:

```bash
CONTROLLER_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-controller:latest
SIDECAR_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-sidecar:latest
AGENTBRIDGE_IMAGE=ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-agentbridge:latest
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

For Envoy, only configured visible HTTP routes are mediated. AgentBridge covers the configured
SLIM route and its supported [A2A](../docs/specs/slim-mediation.md)/[MCP](../docs/specs/mcp-mediation.md)
profile; it does not mediate agent-to-LLM HTTPS. Opaque application HTTPS and unmatched paths
are outside the claim. Set Envoy route `item_kind` to `tool_call` or `l9_message` according to the
governed route; the sample uses `tool_call`. Existing local specs containing `item_kind: http`
must be updated before startup, because that value is now rejected. Classification is configured,
not inferred from payload content. The filter does not authenticate the configured peer IDs.

The journal is best effort for allow and block. Expected records and zero observed drops are
controlled-test requirements, not guarantees across crashes. Paired plaintext settings are a local
exception; production needs configured trust roots, certificates and authorized writer identities.
