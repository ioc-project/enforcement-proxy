# ioc-scaling-enforcement-proxy — Tome Guide

## What this project is

This project provides an enforcement proxy for a multi-agent system (MAS). It
observes and can block in-scope application communication before that
communication reaches its destination.

The initial release covers four traffic paths:

- client to agent;
- agent to external LLM;
- agent to agent (A2A); and
- agent to MCP server.

Traffic may be routed explicitly through the proxy by delegation, or captured
transparently by placing the proxy beside the workload. “All communication”
means all configured, in-scope application traffic: a workload that can bypass
the proxy is not enforced.

## Initial behavior

- Log every intercepted request with its `traceparent` trace ID, source,
  destination, protocol or route, outcome, and block reason when applicable.
- Apply a simple local allow-or-block rule. A block must prevent the upstream
  call and return a clear denial to the caller.
- Establish a concise, auditable request log and a clear blocked-call outcome.
  Advanced policy evaluation follows after the initial release.

## Enforcement mechanism

The initial architecture uses an L7 Envoy HTTP filter/proxy. It can
synchronously stop a request by returning an Envoy local `403` reply instead
of forwarding to the upstream.

Do **not** use eBPF or Wasm to enforce blocks in the initial release. Retain
them as trace-correlation components: eBPF propagates trace context and
discovers participating processes, while the Wasm filter injects a missing
`traceparent`. The Envoy L7 filter/proxy is the sole allow/block decision
point.

## Trace correlation is in scope

Keep W3C `traceparent` propagation across every supported MAS path. The L7
proxy must preserve a valid incoming `traceparent`, create one at the ingress
boundary when it is absent, forward it on the subsequent in-scope call, and
write its trace ID to the request log. This lets one request be followed from
client through agents, LLMs, A2A calls, and MCP calls.

Retain eBPF propagation and the Wasm injector alongside the L7 proxy/filter:
they provide continuous correlation across MAS workloads, while the filter
preserves the request header and owns the enforcement decision. Neither is a
blocking or policy component.
TLS, CONNECT, non-HTTP protocols, and bypass prevention require explicit
design before they can be claimed as covered.

## Canonical sources of truth

- `README.md` — concise project overview and maturity.
- This file — product scope and Tome ingestion guidance.
- `docs/` — charter, team, specs, and tracked decisions; start at `docs/README.md`.
- `AGENTS.md` and `CLAUDE.md` — contributor and agent workflow rules.
- Beads (`bd`) — active work and the roadmap; its local Dolt database is the
  source of truth, not the JSONL export.

## Where to start (for an ingesting agent)

Read in this order, then act from Beads:

1. This file (`.tome/wiki.md`) — product scope and the enforcement invariant.
2. `README.md` — one-paragraph overview and current maturity.
3. `docs/README.md` — charter, team, specs, decisions (the "why").
4. `bd prime` then `bd ready` — the live roadmap and what is workable now.

## Repository map (main software components)

Each folder holds a high-level `README.md`; open it first. Structure only today —
no source or build manifests yet.

| Path | Role | Start here |
|------|------|-----------|
| `backend/` | CE-agnostic sidecar proxy + control plane (Go) — the enforcement core. | `backend/README.md` |
| `backend/api/` | Proto/gRPC + REST contracts and generated stubs. | `backend/api/README.md` |
| `backend/cmd/` | Binary entry points (proxy, operator, propagator, sidecar filter). | `backend/cmd/README.md` |
| `backend/internal/` | CE chain, filter adapter, standalone data plane, operator, BFF. | `backend/internal/README.md` |
| `backend/pkg/` | Public CE author API, `ioc.ce.v1` adapter, eBPF loader, infra. | `backend/pkg/README.md` |
| `backend/bpf/` | eBPF C for trace propagation / process discovery (correlation only). | `backend/bpf/README.md` |
| `frontend/` | React explorer UI — records and cross-hop traces. | `frontend/README.md` |
| `wasm/` | Rust proxy-wasm `traceparent` injector (correlation only). | `wasm/README.md` |
| `sdk/` | Generated client SDK stubs for the proxy/CE contracts. | `sdk/README.md` |
| `deployments/` | Helm/Docker/minikube manifests. | `deployments/README.md` |
| `scripts/` | Proto codegen and minikube helpers. | `scripts/README.md` |

## Project documents

- `docs/charter.md` — mission, scope, non-goals, maturity.
- `docs/team.md` — team and roles.
- `docs/specs/` — initial behavior: traffic paths, request log, enforcement
  rules, CE gRPC contract.
- `docs/decisions/` — tracked decisions (ADRs) — the "why"; open, still-under-
  discussion topics are in `docs/decisions/open-questions.md`.
- `docs/roadmap.md` — human-readable roadmap narrative that points at Beads.

## How to read the roadmap (Beads)

The roadmap lives in **Beads (`bd`)**, not in Markdown. The local Dolt DB is the
source of truth; `docs/roadmap.md` is the human-readable narrative that points
here.

```bash
bd prime                    # load workflow context (run first / after compaction)
bd ready                    # issues ready to work (no blockers)
bd list --status=open       # everything open, incl. the epics that form the roadmap
bd show <id>                # full detail for one epic/issue
bd list --label=discussion  # open questions still under discussion
bd stats                    # open/closed/blocked counts
```

The seven epics (`Enforcement proxy core`, `Request logging & audit`, `Trace
correlation`, `Control plane / operator`, `Cognition Engine integration`,
`Explorer UI`, `Deployments`) are the roadmap. Four `discussion`-labeled issues
track open integration questions (proxy tracing capability, Cognition Fabric fit,
OXP fit, integration use cases/demos).

## What to emphasize in the wiki

- A simple, visible allow/block decision at the MAS communication boundary.
- The four protected traffic paths and whether each is delegated or
  transparently intercepted.
- Evidence that blocked requests never reached their intended upstream.
- The intentionally phased introduction of policy, control-plane, and
  aggregation capabilities.

## What to ignore

- `.beads/embeddeddolt/` and `.dolt/` — generated local issue-store data.
- `.beads/interactions.jsonl` — tool audit data, not product behavior.
- `.claude/`, `.codex/`, Git hooks, and generated files unless they affect
  contributor workflow.
