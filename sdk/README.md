# sdk/

Client SDKs for the proxy and Cognition Engine contracts, generated from the backend
proto definitions.

> **Status:** structure only. High-level README mirrored from the legacy `ioc-proxy`
> project (which shipped generated Python gRPC stubs). No source yet.

## Role

- Give external services and CE authors typed clients for the proxy/propagator and the
  `ioc.ce.v1` CE contract, without depending on the proxy's build.
- Language stubs are **generated** from `backend/api` — treat generated code as
  do-not-edit.

## Tech direction (from legacy)

Python gRPC stubs initially; additional languages follow the same generate-from-proto
model.
