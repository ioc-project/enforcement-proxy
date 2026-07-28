# backend/bpf/

eBPF C sources (Beyla/OBI-derived) for trace-context propagation and process discovery.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.
> In the legacy project this tree is **read-only** and compiled via `bpf2go`.

## Role

- Propagate W3C trace context and discover participating processes across MAS workloads to
  support end-to-end correlation.
- **Correlation only** — nothing here makes an allow/block decision. The L7 Envoy
  filter/proxy is the sole enforcement point (see
  [`../../docs/decisions/0002-ebpf-and-wasm-are-correlation-only.md`](../../docs/decisions/0002-ebpf-and-wasm-are-correlation-only.md)).
- Requires a recent Linux kernel and elevated privileges; see the security/deployment notes.
