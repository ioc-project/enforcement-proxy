# scripts/

Developer tooling and automation helpers.

> **Status:** the Docker-backed Buf generation script and documentation/Beads validation scripts are
> present. Deployment and flavor-specific automation remains future work.

## Role

- **Proto / code generation** — drive `buf` (via Docker) to regenerate the gRPC/REST stubs
  under `backend/api` and the client SDKs.
- **Minikube helpers** — setup, build, deploy, and patch scripts for a local cluster in
  both Istio/Envoy and standalone modes.
