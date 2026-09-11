# wasm/

A Rust proxy-wasm plugin that injects a **missing** W3C `traceparent` header at the
Envoy AUTHN phase so a request can be correlated end-to-end.

> **Status:** implemented as `ioc-traceparent`, built to `wasm32-unknown-unknown` and
> loaded by the Compose runtime before the Go mediation filter.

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

## Build and composition

`deployments/docker/Dockerfile.traceparent-wasm` builds the Rust crate and the
one-shot Compose installer copies `ioc_traceparent.wasm` into Envoy's read-only
Wasm volume. It is installed before the Go filter on both the inbound and
outbound listeners. The module has no CF client, disposition handling, or audit
journal dependency; Envoy remains the proxy and Go remains the mediator.

Its plugin shape follows `../ioc-proxy/wasm/traceparent_injector`: a small
`RootContext`/`HttpContext` extension that adds only a missing header. This
artifact remains Envoy-native rather than adopting that repository's Istio
`WasmPlugin` packaging or eBPF components.
