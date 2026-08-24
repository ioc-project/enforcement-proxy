# backend/api/

The API contracts and generated code for the proxy.

> **Status:** the outbound CF Tracing contract is versioned here. The proxy-owned
> admin, aggregator, and Explorer API surface is still structure only.

## Role

- **`spec/`** — Protocol Buffer sources. The `ioc.cf.*` packages are outbound fabric contracts;
  `ioc.proxy.*` will later define the proxy's own inbound admin and Explorer surface.
- **`server/`** — generated Go protobuf and gRPC stubs. **Do not edit** — regenerate from `spec/`.
- **`client/`** — reserved for the future generated REST client SDK, once the proxy-owned API exists.

Both Cognition Fabric contracts live with the API surface:

- **`ioc.cf.enforcement.v1`** — the Enforcement contract, service `Enforcement`
  (`GetDisposition` / `GetInfo`) — the contract the proxy **calls CF** with; CF calls the Cognition
  Engines behind it
  ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).
  See [`../pkg/README.md`](../pkg/README.md) and
  [`../../docs/specs/enforcement-contract.md`](../../docs/specs/enforcement-contract.md).
- **`ioc.cf.tracing.v1`** — the `Tracing` contract (`Ingest` / `GetInfo`), the emit-only path into CF
  ingestion; see
  [`../../docs/specs/tracing-contract.md`](../../docs/specs/tracing-contract.md) and
  [ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).

## Generation

From the repository root, run:

```bash
make proto
```

The Docker generator pins Buf and the Go code generators, writes Go stubs to `backend/api/server/`,
and writes Python stubs to `sdk/python/`. Run `make proto-lint` before changing a contract.
