# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** the reproducible backend builder Dockerfile is present. Cluster charts, manifests and
> flavor-specific packaging remain outside the enforcement foundation.

## Local enforcement foundation

[`compose/enforcement-foundation.yaml`](compose/enforcement-foundation.yaml) starts only PostgreSQL
and the proxy-owned operator/BFF. `make run-dev` exposes gRPC on `8081` and the read-only gateway on
`8082`. `make run-dev-proxy` additionally starts the standalone HTTP harness on `8080`; CF and the
upstream remain external addresses supplied through environment variables. The compose file never
builds, configures or simulates CFN.

## Role

- **Helm charts** for the proxy/operator (with the MultiAgentSystem CRD — no Cognition Engine
  chain/service CRDs, since CF orchestrates the CEs
  ([ADR 0015](../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)))
  and for the host eBPF propagator DaemonSet.
- **The Cilium flavor** — manifests for mediation and trace propagation as a property of the
  cluster's eBPF data plane, for clusters standardized on Cilium. A first-class flavor with its own
  epic, not a variant of the eBPF path; whether it can mediate L7 L9 messages or only propagate
  traces is the open question its spike exists to answer
  (`ioc-scaling-enforcement-proxy-gxf`, [ADR 0007](../docs/decisions/0007-deployment-flavors.md)).
- **Docker images** for the operator, explorer UI (nginx), and supporting services.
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
