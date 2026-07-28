# backend/api/

The API contracts and generated code for the proxy.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.

## Role

- **`spec/`** — Protocol Buffer sources (`ioc/proxy/v1alpha1`) defining the proxy and
  propagator services; the contract of record.
- **`server/`** — generated gRPC + grpc-gateway (REST) stubs. **Do not edit** — regenerate
  from `spec/` via `scripts/`.
- **`client/`** — generated REST client SDK (its own Go module).

The `ioc.ce.v1` Cognition Engine contract also lives with the API surface; see
[`../pkg/README.md`](../pkg/README.md) and
[`../../docs/specs/ce-grpc-contract.md`](../../docs/specs/ce-grpc-contract.md).
