# backend/pkg/

Public / reusable packages — the parts other services and CE authors may import.

> **Status:** `cfenforcement` and `db` are implemented. CF stubs are consumed from CF's pinned
> module rather than copied into this repository.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `cfenforcement` | The `ioc.cf.enforcement.v1` gRPC **client** the proxy calls CF with (`Enforcement.GetDisposition`). No CE-author API lives here — a CE author generates against CF's contract, not ours ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `propagator` | eBPF loader/bindings for the `traceparent` propagator — the black-box trace path; applies no disposition. |
| `l9`, `grpcserver`, `db`, `log`, `cmd` | Shared infrastructure: classification, gRPC server helpers, persistence, logging, CLI plumbing. |
