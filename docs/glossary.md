# Glossary

Key terms used across this project. Grouped by IoC context, proxy architecture, trace
correlation, and tooling. Terms still under discussion link to
[`decisions/open-questions.md`](decisions/open-questions.md).

## IoC & organization

- **IoC — Internet of Cognition** — the BHAG this project belongs to. Its core is the **L9**
  protocol working with **OXP** (cognitive observability).
- **BHAG** — Big Hairy Audacious Goal; the top level of the portfolio (BHAG › Areas › T3s).
- **Area** — a portfolio grouping under a BHAG. This project's Area is **Cognition Fabric for
  Scaling**.
- **T3 — Tiny Team with Tokens** — a 1–5 person team amplified by models/agents; the unit of
  delivery. This project is the **Enforcement Proxy** T3.
- **TOME — Total Organization Memory Engine** — the derived source of truth; a living wiki an
  agent keeps current. It ingests `.tome/wiki.md`.
- **MAS — Multi-Agent System** — the multi-agent applications the proxy protects.
- **Shared Intent / Shared Context / Collective Innovation** — the three IoC themes: semantic
  alignment on goals (L9), an emergent collective context fabric, and reasoning within safe
  guardrails.

## IoC core & fabric components

- **L9** — the proposed IoC protocol for **semantic alignment and coordination** of a MAS on a
  shared intent, "with guaranteed performance building upon cognitive observability and
  real-time detection of cognitive challenges." The proxy enforces L9-derived decisions.
- **OXP** — the observability stack: **cognitive observability, integration & enrichment**. The
  proxy emits signals to OXP and consumes its enrichment. _(The team has also referred to this
  as "OXB"; naming is being confirmed — see open questions.)_
- **Cognition Fabric (CF)** — the distributive cognitive fabric (knowledge graphs, memories,
  beliefs) that interacts with the MAS and can enforce alignment and governance. Its components
  include the Cognition Store, COGS CE, OXP, **Enforcement** (this proxy), and Interaction. A
  peer **CF** T3 shares our Area.
- **Cognition Store** — the fabric's store of collective/shared context.
- **COGS CE** — a Cognition Engine associated with the Cognition Store / fabric.
- **CE — Cognition Engine** — a standalone gRPC service the proxy dials for a decision; acts as
  an **accelerator** (speeds problem-solving) or a **guardrail** (enforces compliance, safety,
  constraints). See [ADR 0004](decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md).
- **CASA CE / CASA SLM** — governance Cognition Engines / small language model providing
  guardrails.
- **Security Detections CE / Security Investigations CE** — governance CEs for security
  detection and investigation.
- **MAS-Lab** — a Core-area environment for exercising multi-agent systems (candidate proxy
  validation environment — under discussion).
- **Mycelium** — the IoC reference implementation / playground (candidate demo environment —
  under discussion).

## Proxy architecture & enforcement

- **Enforcement Proxy** — this project; the **Enforcement** node of the Cognition Fabric.
- **Enforcement point / decision point** — the single place an allow/block decision is made:
  the **L7 Envoy HTTP filter/proxy**. See [ADR 0001](decisions/0001-l7-envoy-sole-enforcement-point.md).
- **L7** — the application layer; the proxy enforces at HTTP/L7.
- **Envoy** — the proxy/filter runtime; the enforcement filter runs as an
  `envoy.filters.http.golang` Go filter (`.so`).
- **Local 403** — an Envoy-generated `403` reply returned on a block, so the upstream call
  never happens.
- **Allow / block** — the two enforcement outcomes for an intercepted request.
- **Cognition Engine guardrail** — a CE used to enforce compliance/safety/constraints on a
  request (see CE).
- **Standalone proxy** — a plain Go HTTP reverse-proxy data plane for local dev (no Envoy).
- **Operator** — the Kubernetes operator that discovers MAS ports, injects sidecars, and serves
  the aggregator API.
- **Sidecar / EnvoyFilter / WasmPlugin** — the injected per-workload proxy and its Envoy/Wasm
  configuration resources.
- **Aggregator** — the operator's cluster-wide API exposing captured records.
- **BFF — backend-for-frontend** — the tier that adapts captured records/metrics/traces for the
  explorer UI.
- **Explorer UI** — the React app that renders records and cross-hop traces.
- **`ioc.ce.v1`** — the versioned gRPC contract a CE implements: **`Evaluate`** (allow/deny) and
  **`GetInfo`** (capabilities). See [`specs/ce-grpc-contract.md`](specs/ce-grpc-contract.md).
- **Four traffic paths** — the protected MAS paths: client→agent, agent→external LLM,
  agent→agent (A2A), agent→MCP server. See [`specs/traffic-paths.md`](specs/traffic-paths.md).
- **A2A** — agent-to-agent communication.
- **MCP — Model Context Protocol** — the protocol for agent↔tool/server calls; one protected
  path is agent→MCP server.
- **Delegation vs transparent interception** — traffic routed through the proxy on purpose vs.
  captured beside the workload without the caller targeting it.
- **Gray-box** — a MAS where agents can't be fully designed/modified from scratch (e.g.
  cross-vendor); enforcement relies on interception, not agent cooperation.
- **Bypass / non-bypassability** — a workload that can avoid the proxy is not enforced; ensuring
  it cannot bypass is a first-order concern.
- **Request log / audit record** — the structured record per intercepted request (trace ID,
  source, destination, protocol/route, outcome, block reason). See
  [`specs/request-log.md`](specs/request-log.md).

## Trace correlation

- **traceparent** — the W3C Trace Context header carrying the **trace ID** used to correlate a
  request across MAS hops. See [ADR 0003](decisions/0003-traceparent-propagation-in-scope.md).
- **Trace correlation** — following one request end-to-end across the four paths by trace ID.
- **eBPF propagator** — a host component that propagates trace context and discovers processes.
  **Correlation only** — never enforces. See
  [ADR 0002](decisions/0002-ebpf-and-wasm-are-correlation-only.md).
- **Wasm / proxy-wasm injector** — a Rust Envoy plugin that injects a missing `traceparent`.
  **Correlation only** — never enforces.
- **Cognitive observability** — observing MAS cognitive communication (fed by trace correlation
  and the request log) for OXP and L9.

## Tooling

- **Beads / `bd`** — the issue tracker holding the roadmap and tasks; the local **Dolt** DB is
  the source of truth, `.beads/issues.jsonl` is a passive export.
- **Dolt** — the versioned SQL database backing Beads (`bd dolt push/pull`).
- **ADR** — Architecture Decision Record; the numbered files in
  [`decisions/`](decisions/README.md).
