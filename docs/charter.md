# Project Charter

## Mission

Provide an enforcement proxy for a multi-agent system (MAS) that observes and can block
in-scope application communication **before** it reaches its destination — giving a single,
visible, auditable allow/block decision point at the MAS communication boundary.

## In scope (initial release)

- Protect four traffic paths: **client → agent**, **agent → external LLM**,
  **agent → agent (A2A)**, and **agent → MCP server**.
- Route traffic through the proxy by explicit delegation, or capture it transparently by
  placing the proxy beside the workload.
- **Log** every intercepted request: `traceparent` trace ID, source, destination,
  protocol/route, outcome, and block reason when applicable.
- Apply a **simple local allow/block rule**; a block prevents the upstream call and returns
  a clear denial to the caller.
- Keep **W3C `traceparent` correlation** across every supported MAS path.

## Non-goals (initial release)

- Advanced policy evaluation — follows after the initial release (via the Cognition Engine).
- TLS interception, HTTP `CONNECT`, and non-HTTP protocols — require explicit design before
  they can be claimed as covered.
- Bypass prevention — a workload that can bypass the proxy is not enforced; hardening this
  needs explicit design.
- Using eBPF or Wasm to enforce blocks — they are retained for **correlation only**.

## Enforcement principle

The **L7 Envoy HTTP filter/proxy is the sole allow/block decision point** and returns an
Envoy local `403` on a block. eBPF (trace propagation / process discovery) and the Wasm
`traceparent` injector are correlation-only and never make enforcement decisions. See
[`decisions/`](decisions/README.md).

## Maturity

Pre-implementation. The repository currently contains this structure, high-level component
READMEs, docs, and a Beads-backed roadmap — no proxy implementation, API contract, tests,
or deployment manifests yet.

## Team

See [`team.md`](team.md).
