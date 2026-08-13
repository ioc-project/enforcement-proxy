# frontend/

The explorer UI: a React/TypeScript single-page app that surfaces what the proxy
captured — the evidence record for every mediated item, the `Disposition` applied to it, and
cross-hop traces. **Evidence & explorer** is one of the architecture's three pillars, so this is
not a convenience surface: it is where a disposition becomes falsifiable.

> **Status:** structure only. High-level README that describes the intended UI mirrored
> from the legacy `ioc-proxy` project. No source yet.

## Role

- Render the evidence record for each mediated item — source, destination, protocol/route,
  the `Disposition` (`allow` / `block`; `modify` / `inject` deferred by
  [ADR 0013](../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)), the deciding CE
  as reported by CF, and the reason.
- **Show the submitted form beside the applied form.** On `modify` the diff is the point; on
  `inject` every added message must be visibly fabric-origin rather than something an agent said;
  on `block` the record must show the upstream was never called. See
  [`../docs/specs/request-log.md`](../docs/specs/request-log.md).
- Follow a single request across MAS hops by trace ID (client → agent → LLM → A2A → MCP → TOOLS).
- Show live metrics and the proxy's own configuration. **Not CE configuration** — the proxy holds no
  CE registry or chain to configure; CE selection is CF's
  ([ADR 0015](../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).
- Connect to the **sidecar admin API** (per-pod) or the **operator aggregator API**
  (cluster-wide).

## Tech direction (from legacy)

React 19 + TypeScript, Vite, shadcn/ui + Radix + Tailwind, TanStack Query/Table,
`@xyflow/react` for the trace graph, Recharts, Playwright for E2E. The API client is
generated from the backend proto/OpenAPI contracts.
