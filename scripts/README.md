# scripts/

Developer tooling and automation helpers.

> **Status:** Buf generation plus documentation consistency scripts are present. They generate the
> AuditRecord contracts and preserve the external CF client boundary; deployment and flavor-specific
> automation remains target work.

## Role

- **Proto / code generation** — drive `buf` (via Docker) to regenerate the gRPC/REST stubs
  under `backend/api` and the client SDKs.
- **Enforcement runtime bootstrap** — [`run-enforcement-proxy-runtime.sh`](run-enforcement-proxy-runtime.sh)
  starts this repository's opt-in Envoy/audit runtime Compose against an externally available CF
  endpoint. It requires locally provisioned CF MAS/agent IDs and never creates or simulates CF
  identities.
- **Minikube helpers** — setup, build, deploy, and patch scripts for a local cluster in
  both Istio/Envoy and standalone modes.
