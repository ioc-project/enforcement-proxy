# scripts/

Developer tooling and automation helpers.

> **Status:** Buf generation plus documentation consistency scripts are present. They generate the
> AuditRecord contracts and preserve the external CF client boundary; deployment and flavor-specific
> automation remains target work.

## Role

- **Proto / code generation** — drive `buf` (via Docker) to regenerate the gRPC/REST stubs
  under `backend/api` and the client SDKs.
- **Minikube helpers** — setup, build, deploy, and patch scripts for a local cluster in
  both Istio/Envoy and standalone modes.
