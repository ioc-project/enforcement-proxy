# 0002 — eBPF and Wasm are correlation-only, not enforcement

**Status:** Accepted

## Context

The project retains eBPF and a Wasm filter from the legacy design. Both touch traffic and
could, in principle, be made to block — but using them for enforcement would split the
decision path away from the L7 proxy (see
[0001](0001-l7-envoy-sole-enforcement-point.md)).

## Decision

In the initial release, **eBPF and Wasm are correlation-only** and never make an allow/block
decision:

- **eBPF** propagates W3C trace context and discovers participating processes across MAS
  workloads.
- **Wasm** injects a missing `traceparent` header at the Envoy AUTHN phase.

## Consequences

- The enforcement decision stays solely with the L7 Envoy filter/proxy.
- eBPF/Wasm improve end-to-end correlation without adding a second, harder-to-audit blocking
  path.
- Whether the proxy's tracing capability should grow beyond this is an
  [open question](open-questions.md).
