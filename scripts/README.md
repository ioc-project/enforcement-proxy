# scripts/

Developer tooling and automation helpers.

> **Status:** structure only. High-level README mirrored from the legacy `ioc-proxy`
> project. No scripts yet.

## Role

- **Proto / code generation** — drive `buf` (via Docker) to regenerate the gRPC/REST stubs
  under `backend/api` and the client SDKs.
- **Minikube helpers** — setup, build, deploy, and patch scripts for a local cluster in
  both Istio/Envoy and standalone modes.
