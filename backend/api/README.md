# backend/api/

The API contracts and generated code for the proxy.

> **Status:** `AuditRecord v1` source proto, Buf configuration and generated Go/gRPC/gateway stubs
> are present. The proxy-owned API remains separate from CF's outbound enforcement contract.

## Role

- **`spec/`** — Protocol Buffer sources (`ioc/proxy/v1`) defining the proxy and
  propagator services; the contract of record. **This is not a third fabric contract.** It is the
  proxy's own inbound admin/propagator surface — the "two contracts, both with CF, and no third"
  claim counts *outbound fabric* contracts, of which there are exactly two, below.
- **`server/`** — generated gRPC + grpc-gateway (REST) stubs. **Do not edit** — regenerate
  from `spec/` via `scripts/`.
- **`client/`** — generated REST client SDK (its own Go module).

Both Cognition Fabric contracts live with the API surface:

- **`ioc.cf.enforcement.v1`** — the Enforcement contract, service `Enforcement`
  (`GetDisposition` / `GetInfo`) — the contract the proxy **calls CF** with; CF calls the Cognition
  Engines behind it
  ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).
  See [`../pkg/README.md`](../pkg/README.md) and
  [`../../docs/specs/enforcement-contract.md`](../../docs/specs/enforcement-contract.md).
- **`ioc.cf.tracing.v1`** — the Tracing contract (`Ingest` / `GetInfo`), the emit-only path into CF
  ingestion; see
  [`../../docs/specs/tracing-contract.md`](../../docs/specs/tracing-contract.md) and
  [ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
