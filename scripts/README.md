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
- **Envoy composition E2E** — [`envoy_composition_e2e.py`](envoy_composition_e2e.py) drives a
  provisioned runtime and CF fixture through inbound allow, outbound allow, block, and fail-closed
  failure paths. Set `ENVOY_COMPOSITION_E2E=1` and provide the four fixture URLs,
  `ENVOY_E2E_JOURNAL_URL`, and `ENVOY_E2E_ADMIN_URL`; it verifies Envoy's
  Proxy-Wasm injection counter and final allow evidence in the proxy-owned journal.
- **Minikube helpers** — setup, build, deploy, and patch scripts for a local cluster in
  both Istio/Envoy and standalone modes.
