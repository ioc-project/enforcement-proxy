# backend/api/

The API contracts and generated code for the proxy.

> **Status:** `AuditRecord v1` source proto, Buf configuration and generated Go/gRPC/gateway stubs
> are present. `EnforcementService` stays reserved in the proto but has no registered server in this
> foundation; the HTTP gateway remains audit read-only.

`ioc-proxy-controller` serves `AuditService`. CF enforcement remains an external contract consumed through
the reusable client module; a future mediating component may implement the reserved proxy boundary.

## Role

- **`spec/`** — Protocol Buffer sources (`ioc/proxy/v1`) defining the **audit service** plus a
  reserved, unimplemented `EnforcementService` stub; the contract of record. *Corrected 2026-09-04:
  read "defining the proxy and **propagator** services" until then — there is no propagator service in
  `spec/`.* **This is not a third fabric contract.** It is the
  proxy's own inbound admin/propagator surface — the "two contracts, both with CF, and no third"
  claim counts *outbound fabric* contracts, of which there are exactly two, below.
- **`server/`** — generated gRPC + grpc-gateway (REST) stubs. **Do not edit** — regenerate
  from `spec/` via `scripts/`.
- ~~**`client/`** — generated REST client SDK (its own Go module).~~ **Does not exist.** *Corrected
  2026-09-04: this directory has never been created. `buf.gen.yaml` wires go, go-grpc and
  grpc-gateway only; generated stubs land in `server/`.*

The proxy consumes the following Cognition Fabric contracts as external dependencies:

- **`ioc.cf.enforcement.v1`** — the Enforcement contract, service `Enforcement`, with **exactly one
  RPC: `GetDisposition`** — the contract the proxy **calls CF** with; CF calls the Cognition
  Engines behind it. *Corrected 2026-09-04: read "(`GetDisposition` / `GetInfo`)" until then —
  **CF's published service has no `GetInfo`** (`-4t7`). **Published by CF and already vendored:**
  `ioc-scale-cfn-svc`, pinned in [`../go.mod`](../go.mod) at 2026-08-21, consumed rather than copied,
  which is why no `ioc.cf.*` proto appears under `spec/`.*
  ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).
  See [`../pkg/README.md`](../pkg/README.md) and
  [`../../docs/specs/enforcement-contract.md`](../../docs/specs/enforcement-contract.md).
- **`ioc.cf.tracing.v1`** — the Tracing contract (`Ingest` / `GetInfo`), the emit-only path into CF
  ingestion; see
  [`../../docs/specs/tracing-contract.md`](../../docs/specs/tracing-contract.md) and
  [ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
