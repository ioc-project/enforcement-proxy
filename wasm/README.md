# wasm/

A Rust proxy-wasm plugin that injects a **missing** W3C `traceparent` header at the
Envoy AUTHN phase so a request can be correlated end-to-end.

> **Status:** structure only. High-level README mirrored from the legacy `ioc-proxy`
> project. No source yet.

## Role

- Ensure every in-scope request carries a `traceparent` for correlation, creating one
  only when it is absent.
- **Correlation only** — this plugin never makes an allow/block decision. The L7 Envoy
  filter/proxy is the sole enforcement point (see
  [`../docs/decisions/`](../docs/decisions/)).

## Tech direction (from legacy)

Rust, `proxy-wasm`, built as a WasmPlugin loaded by Envoy.
