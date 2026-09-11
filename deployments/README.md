# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** the reproducible backend builder and opt-in local enforcement runtime Compose are present.
> Cluster charts and flavor-specific manifests remain target architecture.

## Enforcement runtime Compose (opt-in)

[`compose/enforcement-proxy-runtime/compose.yaml`](compose/enforcement-proxy-runtime/compose.yaml) starts the
complete local enforcement-proxy runtime: its PostgreSQL audit store, AuditRecord BFF with a
read-only HTTP surface and an internal gRPC journal receiver,
the Envoy Go filter installer, Envoy, and a deliberately small HTTP upstream used only to demonstrate
forwarding. It attaches Envoy to the Docker network containing the externally running CF endpoint; it
does **not** create, configure, or mock CF, MAS identities, or Cognition Engines.

Set `ENFORCEMENT_FAILURE_POSTURE` to `fail_closed` (the default) or explicitly to `fail_open`.
On a CF failure the closed posture emits a local `403`; both postures record the configured posture
and a classified CF trigger in the audit record.

Start the CF deployment independently. Then create the runtime environment and the deployment-owned
sidecar route specification. Populate the latter with the real MAS and agent IDs provisioned through
the CF management plane:

```bash
cp compose/enforcement-proxy-runtime/integration.env.sample compose/enforcement-proxy-runtime/integration.env
cp compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample compose/enforcement-proxy-runtime/sidecar-spec.yaml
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
development setup; TLS stays the client default. The Envoy filter gets only the four CF references —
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
`AUDIT_JOURNAL_TLS_KEY_FILE`; the controller requires its corresponding
`BFF_GRPC_TLS_*` files and a comma-separated `BFF_GRPC_AUDIT_WRITER_IDENTITIES`
allow-list of workload URI SANs. The controller accepts `AppendAuditRecord` only
from a certificate chained to its journal CA whose URI SAN is allowed. The sample
uses the deliberately explicit paired `*_ALLOW_INSECURE_LOCAL=true` flags solely
for its local, plaintext Compose network. Never use those flags in a deployed
environment.

## Role

- **The AgentBridge's deployment and SLIM control-plane configuration** — the **first** packaging
  artifact since [ADR 0023](../docs/decisions/0023-the-agentbridge-is-the-default-flavor.md) made the
  AgentBridge the default flavor and December's lead deliverable. It registers as a first-class SLIM
  application under its own hierarchical name, so what is packaged here is the operator-run channel
  manager and controller configuration that steers governed sessions to it — not a network
  interception manifest ([ADR 0010](../docs/decisions/0010-slim-mediation-endpoint-flavor.md),
  `ioc-scaling-enforcement-proxy-02j`). Optional beside it: **containment-layer** configuration —
  the kernel egress allow-list and exit gate, off by default
  ([ADR 0022](../docs/decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md),
  `-02j.7`).
- **Helm charts** for the proxy/operator (with the MultiAgentSystem CRD — no Cognition Engine
  chain/service CRDs, since CF orchestrates the CEs
  ([ADR 0015](../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md))).
- ~~and for the **host eBPF propagator DaemonSet**.~~ **Retired 2026-09-04, and it should have gone
  on 2026-08-28.** Since
  [ADR 0018](../docs/decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) the proxy
  ships **no privileged eBPF loader** — no DaemonSet of its own, no `CAP_BPF`, no kernel-version
  commitment — so **this chart is not a December artifact and must not be built against a loader the
  project has decided not to ship.** ADR 0018 named this file by name in its consequences and
  [`../docs/architecture.md`](../docs/architecture.md) has recorded that the line "still lists" it;
  this is that line finally being corrected. Black-box propagation is the Envoy filter plus the Wasm
  injector, and tracing as a whole is unscheduled
  ([ADR 0024](../docs/decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)).
- **The Cilium flavor** — manifests for mediation and trace propagation as a property of the
  cluster's eBPF data plane, for clusters standardized on Cilium. A first-class flavor with its own
  epic, not a variant of the eBPF path; whether it can mediate L7 L9 messages or only propagate
  traces is the open question its spike exists to answer
  (`ioc-scaling-enforcement-proxy-gxf`, [ADR 0007](../docs/decisions/0007-deployment-flavors.md)).
- **Docker images** for BFF, explorer UI (nginx), and supporting services.
- **The container-supervisor flavor** — the supervisor base image and the entrypoint guidance for
  rebasing an agent image onto it, plus compose examples for a MAS running **without Kubernetes**.
  The supervisor runs as PID 1, spawns the original container command as its child, and mediates it;
  adoption is an image change, not a code change
  (`ioc-scaling-enforcement-proxy-df5`, [ADR 0007](../docs/decisions/0007-deployment-flavors.md)).
- **Minikube / Kubernetes manifests** for local and test deployment, including EnvoyFilter
  and sidecar configuration.

Every flavor packaged here implements the **same two contracts** — Enforcement (`ioc.cf.enforcement.v1`) and
Tracing (`ioc.cf.tracing.v1`). The in-process interceptor SDK is the one flavor that needs nothing
from this directory; it lives in [`../sdk/`](../sdk/README.md).

Constraints, degradation modes, and the today-vs-target distinction for each flavor packaged here —
including why eBPF ships as an optional add-on rather than a standalone flavor, and the fallback if
the Cilium spike (`ioc-scaling-enforcement-proxy-edg.1`) concludes observe-only — are detailed in
[`../docs/architecture.md`](../docs/architecture.md#deployment-environments-constraints-and-degradation-modes),
not restated here.

## Tech direction (from legacy)

Helm, Docker, Kubernetes CRDs, Istio/Envoy, Cilium, minikube for local runs.
