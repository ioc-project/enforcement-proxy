# ioc-scaling-enforcement-proxy

`ioc-scaling-enforcement-proxy` observes and enforces communication at the boundary
between clients, agents, MCP servers, and external LLM services. It provides a
single point to log, allow, or block an in-scope request before it reaches its
destination.

## Current status

Pre-implementation. The repository now contains the high-level component
structure (skeleton folders with READMEs mirrored from the legacy project), a
`docs/` set (charter, team, specs, decisions), and a Beads-backed roadmap. It has
no proxy implementation, API contract, tests, or deployment manifests yet.

## Repository layout

- `backend/`, `frontend/`, `wasm/`, `sdk/`, `deployments/`, `scripts/` — the main
  software components; each has a README describing its role (start with
  [`backend/README.md`](backend/README.md)).
- [`docs/`](docs/README.md) — charter, team, roadmap, specs, and tracked decisions.
- The roadmap lives in Beads; see [`docs/roadmap.md`](docs/roadmap.md).

## Architecture direction

- Protect client-to-agent, agent-to-LLM, agent-to-agent, and agent-to-MCP
  traffic through explicit delegation or transparent workload interception.
- Use an L7 Envoy HTTP filter/proxy as the allow/block decision point. A block
  prevents the upstream call and returns a clear denial to the caller.
- Keep W3C `traceparent` correlation across MAS hops. eBPF propagation and the
  Wasm header injector support that correlation; they do not make enforcement
  decisions.
- Record the trace ID, source, destination, route, outcome, and applicable
  block reason for every intercepted request.

## Project guides

- [`.tome/wiki.md`](.tome/wiki.md) is the architecture and Tome-ingestion
  guide.
- [`AGENTS.md`](AGENTS.md) and [`CLAUDE.md`](CLAUDE.md) define the contributor
  and agent workflow.
- The project uses Beads for durable task tracking. In an initialized local
  workspace, start with `bd prime`, then use `bd ready` to find work.
