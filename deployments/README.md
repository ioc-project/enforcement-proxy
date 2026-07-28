# deployments/

Everything needed to deploy the enforcement proxy stack to a cluster.

> **Status:** structure only. High-level README mirrored from the legacy `ioc-proxy`
> project. No charts or manifests yet.

## Role

- **Helm charts** for the proxy/operator (with CRDs for the Cognition Engine chain/service
  and the MultiAgentSystem) and for the host eBPF propagator DaemonSet.
- **Docker images** for the operator, explorer UI (nginx), and supporting services.
- **Minikube / Kubernetes manifests** for local and test deployment, including EnvoyFilter
  and sidecar configuration.

## Tech direction (from legacy)

Helm, Docker, Kubernetes CRDs, Istio/Envoy, minikube for local runs.
