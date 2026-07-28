# backend/cmd/

Binary entry points. Each subdirectory is a `main` package / deployable command.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.

## Commands (from legacy)

| Command | Role |
|---------|------|
| `ioc-proxy-standalone` | Plain Go HTTP reverse-proxy data plane for local dev (no Envoy). |
| `ioc-proxy-operator` | Kubernetes operator + aggregation server (composition root); watches CRDs, discovers MAS ports, serves the aggregator API. |
| `ioc-ebpf-propagator` | Host eBPF W3C `traceparent` propagator (correlation only; requires a recent kernel). |
| `ioc-sidecar-core` | Envoy Go HTTP filter shared library (`ioc_sidecar_core.so`) — the L7 enforcement point. |
| `ioc-sidecar-debug` | Dev-only ext_proc debug sidecar. |

The sidecar filter is the **sole allow/block decision point**; the propagator is
correlation-only.
