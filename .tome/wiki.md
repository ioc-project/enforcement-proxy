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
- `AGENTS.md` and `CLAUDE.md` — contributor and agent workflow rules.
- Beads (`bd`) — active work and decisions; its local Dolt database is the
  source of truth, not the JSONL export.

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
