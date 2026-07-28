# frontend/

The explorer UI: a React/TypeScript single-page app that surfaces what the proxy
captured — intercepted request records, allow/block outcomes, and cross-hop traces.

> **Status:** structure only. High-level README that describes the intended UI mirrored
> from the legacy `ioc-proxy` project. No source yet.

## Role

- Render intercepted request records (source, destination, protocol/route, outcome,
  block reason) so an operator can see what was allowed or blocked.
- Follow a single request across MAS hops by trace ID (client → agent → LLM → A2A → MCP).
- Show CE configuration and live metrics.
- Connect to the **sidecar admin API** (per-pod) or the **operator aggregator API**
  (cluster-wide).

## Tech direction (from legacy)

React 19 + TypeScript, Vite, shadcn/ui + Radix + Tailwind, TanStack Query/Table,
`@xyflow/react` for the trace graph, Recharts, Playwright for E2E. The API client is
generated from the backend proto/OpenAPI contracts.
