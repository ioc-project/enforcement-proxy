# wasm/

A Rust proxy-wasm plugin that injects a **missing** W3C `traceparent` header at the
Envoy AUTHN phase so a request can be correlated end-to-end.

> **Status:** structure only. High-level README mirrored from the legacy `ioc-proxy`
> project. No source yet.

## Role

- Ensure every in-scope request carries a `traceparent` for correlation, creating one
  only when it is absent.
- Part of the **black-box trace path** into **CF ingestion** over `ioc.cf.tracing.v1` — how an
  uninstrumented MAS becomes observable to the fabric with no application change
  ([ADR 0008](../docs/decisions/0008-white-box-and-black-box-operating-models.md),
  [ADR 0009](../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
- **Applies no `Disposition`.** The disposition comes from a Cognition Engine over the Enforcing CF
  APIs and is applied by the mediating component — the Envoy Go HTTP filter on this flavor
  ([ADR 0001](../docs/decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)).

## Tech direction (from legacy)

Rust, `proxy-wasm`, built as a WasmPlugin loaded by Envoy.
