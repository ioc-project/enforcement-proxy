# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** structure only. High-level README mirrored from the legacy `ioc-proxy`
> project. No charts or manifests yet.

## Role

- **Helm charts** for the proxy/operator (with CRDs for the Cognition Engine chain/service
  and the MultiAgentSystem) and for the host eBPF propagator DaemonSet.
- **The Cilium flavor** — manifests for mediation and trace propagation as a property of the
  cluster's eBPF data plane, for clusters standardized on Cilium. A first-class flavor with its own
  epic, not a variant of the eBPF path; whether it can mediate L7 L9 messages or only propagate
  traces is the open question its spike exists to answer
  (`ioc-scaling-enforcement-proxy-gxf`, [ADR 0007](../docs/decisions/0007-deployment-flavors.md)).
- **Docker images** for the operator, explorer UI (nginx), and supporting services.
- **Minikube / Kubernetes manifests** for local and test deployment, including EnvoyFilter
  and sidecar configuration.

Every cluster flavor packaged here implements the **same two contracts** — Enforcement
(`ioc.ce.v1`) and Tracing (`ioc.cf.tracing.v1`). The in-process interceptor SDK is the one flavor
that needs no manifests; it lives in [`../sdk/`](../sdk/README.md).

## Tech direction (from legacy)

Helm, Docker, Kubernetes CRDs, Istio/Envoy, Cilium, minikube for local runs.
