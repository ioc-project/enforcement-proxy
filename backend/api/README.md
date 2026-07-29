# backend/api/

The API contracts and generated code for the proxy.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.

## Role

- **`spec/`** — Protocol Buffer sources (`ioc/proxy/v1alpha1`) defining the proxy and
  propagator services; the contract of record.
- **`server/`** — generated gRPC + grpc-gateway (REST) stubs. **Do not edit** — regenerate
  from `spec/` via `scripts/`.
- **`client/`** — generated REST client SDK (its own Go module).

Both Cognition Fabric contracts live with the API surface:

- **`ioc.ce.v1`** — the Enforcement contract (`Evaluate` / `GetInfo`); see
  [`../pkg/README.md`](../pkg/README.md) and
  [`../../docs/specs/ce-grpc-contract.md`](../../docs/specs/ce-grpc-contract.md).
- **`ioc.cf.tracing.v1`** — the Tracing contract (`Ingest` / `GetInfo`), the emit-only path into CF
  ingestion; see
  [`../../docs/specs/tracing-contract.md`](../../docs/specs/tracing-contract.md) and
  [ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
