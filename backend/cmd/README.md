# backend/cmd/

Binary entry points. Each subdirectory is a `main` package / deployable command.

> **Status:** `ioc-proxy-controller` owns audit reads and internal journal appends, while its HTTP
> gateway remains read-only; `ioc-sidecar-core` is the
> Envoy Go-filter data plane. Kubernetes injection and the other entries remain target architecture.

## Implemented commands

| Command | Role |
|---------|------|
| `ioc-proxy-controller` | AuditRecord composition root: PostgreSQL-backed gRPC reads and internal journal appends, plus a read-only HTTP gateway. |
| `ioc-sidecar-core` | Envoy Go HTTP filter shared library (`ioc_sidecar_core.so`) — buffers explicitly configured HTTP paths, submits only CF references, and applies `allow` / `block`. |

## Retained architecture targets

| Target | Intended role |
|---------|---------------|
| `ioc-ebpf-propagator` | Host eBPF W3C `traceparent` propagator — the future black-box trace path into CF ingestion; applies no disposition. |
| `ioc-sidecar-debug` | Dev-only ext_proc debug sidecar. |

The sidecar filter is the **mediating component**: it applies the `Disposition` a Cognition
Engine decided and CF returned over the Enforcing CF APIs — `allow` and `block` in the initial
delivery, with `modify` and `inject` deferred
([ADR 0013](../../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)). It is not the
source of the decision. The propagator carries trace context and applies nothing. See
[ADR 0001](../../docs/decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) and
[ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).

The sidecar is a shared library, so it is built through `make sidecar-build` rather than `go run`.
For the local controller, PostgreSQL and Envoy runtime, use the opt-in commands documented in
[`../../deployments/README.md`](../../deployments/README.md#enforcement-runtime-compose-opt-in).
