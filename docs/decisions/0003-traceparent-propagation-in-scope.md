# 0003 — W3C `traceparent` propagation is in scope

**Status:** Accepted

## Context

To make the allow/block decision auditable and to follow a request across MAS hops, each
request needs a stable correlation ID. W3C `traceparent` is the standard carrier.

## Decision

W3C `traceparent` propagation is **in scope** for the initial release. The L7 proxy must:

1. **Preserve** a valid incoming `traceparent`.
2. **Create** one at the ingress boundary when it is absent.
3. **Forward** it on the subsequent in-scope call.
4. **Write** its trace ID to the request log.

This applies across all four MAS paths (client→agent, agent→LLM, A2A, agent→MCP).

## Consequences

- A single request is followable end-to-end by trace ID, through agents, LLMs, A2A, and MCP.
- The Wasm injector and eBPF propagator support this correlation without making enforcement
  decisions (see [0002](0002-ebpf-and-wasm-are-correlation-only.md)).
- How much tracing the proxy itself should emit, and how it feeds an external observability
  stack, is an [open question](open-questions.md).
