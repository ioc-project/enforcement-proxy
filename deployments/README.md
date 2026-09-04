# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** the reproducible backend builder and local Compose foundation are present. Cluster
> charts, mediation/data-plane packaging and flavor-specific manifests remain target architecture.

## Local foundation

[`compose/enforcement-foundation.yaml`](compose/enforcement-foundation.yaml) starts only PostgreSQL
and `ioc-proxy-controller`, exposing audit gRPC on `8081` and its read-only gateway on `8082`.
It never starts, configures or simulates CF; the reusable CF client is exercised by tests until a
mediating component owns its runtime connection. Building the local image needs an SSH agent authorised for the private
CF Go module (`SSH_AUTH_SOCK` must be available to Docker BuildKit).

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
