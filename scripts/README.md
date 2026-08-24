# scripts/

`proto/docker/` contains the reproducible Buf generator for the API contract. Run it through
`make proto` at the repository root; generated Go and Python stubs are versioned and must not be
edited by hand.

Developer tooling and automation helpers.

> **Status:** the Docker-based Buf generator exists. Deployment and other automation remain
> structure only.

## Role

- **Proto / code generation** — drive `buf` (via Docker) to regenerate the gRPC stubs under
  `backend/api` and the client SDKs.
- **Minikube helpers** — setup, build, deploy, and patch scripts for a local cluster in
  both Istio/Envoy and standalone modes.
