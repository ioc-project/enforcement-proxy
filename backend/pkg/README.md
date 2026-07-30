# backend/pkg/

Public / reusable packages — the parts other services and CE authors may import.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `ce` | **Public CE author API** — the primary extension point for writing a Cognition Engine that returns a `Disposition`. |
| `cegrpc` | The `ioc.ce.v1` gRPC adapter for out-of-process CEs the proxy dials. |
| `propagator` | eBPF loader/bindings for the `traceparent` propagator — the black-box trace path; applies no disposition. |
| `l9`, `grpcserver`, `db`, `log`, `cmd` | Shared infrastructure: classification, gRPC server helpers, persistence, logging, CLI plumbing. |
