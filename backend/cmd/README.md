# backend/cmd/

Binary entry points. Each subdirectory is a `main` package / deployable command.

> **Status:** standalone, operator/BFF and sidecar-core module entrypoints exist. The HTTP harness
> is configured metadata-only until the L9/tool adapter is specified; the concrete Envoy ABI binding
> remains dependent on the Envoy development environment.

## Commands (from legacy)

| Command | Role |
|---------|------|
| `ioc-proxy-standalone` | Plain Go HTTP reverse-proxy data plane for local dev (no Envoy). |
| `ioc-proxy-operator` | Kubernetes operator + aggregation server (composition root); watches CRDs, discovers MAS ports, serves the aggregator API. |
| `ioc-ebpf-propagator` | Host eBPF W3C `traceparent` propagator — the black-box trace path into CF ingestion; applies no disposition (requires a recent kernel). |
| `ioc-sidecar-core` | Envoy Go HTTP filter shared library (`ioc_sidecar_core.so`) — buffers the mediated item, submits it, and applies the `Disposition`. |
| `ioc-sidecar-debug` | Dev-only ext_proc debug sidecar. |

The sidecar filter is the **mediating component**: it applies the `Disposition` a Cognition
Engine decided and CF returned over the Enforcing CF APIs — `allow` and `block` in the initial
delivery, with `modify` and `inject` deferred
([ADR 0013](../../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)). It is not the
source of the decision. The propagator carries trace context and applies nothing. See
[ADR 0001](../../docs/decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) and
[ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
