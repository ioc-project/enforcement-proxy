# 0004 — The Cognition Engine is an out-of-process gRPC service

**Status:** Accepted

## Context

Policy evaluation beyond the simple local allow/block rule needs to evolve independently of
the proxy, potentially in other languages, without risking the proxy's stability.

## Decision

A **Cognition Engine (CE) is a standalone gRPC service** the proxy dials over the versioned
`ioc.ce.v1` contract (`Evaluate` for allow/deny, `GetInfo` for capabilities) — not code that
runs inside the proxy. The proto contract is committed so any CE can generate or vendor it.

## Consequences

- **Process & crash isolation** — a CE failure is a gRPC error the proxy's fail-mode logic
  resolves, never a proxy crash.
- **Independent build & release** and **polyglot** CEs (any language with a gRPC stack).
- **Clean repo boundary** — a CE depends only on the generated contract package.
- Chain orchestration, admin, and filter handling stay proxy-side. See
  [`../specs/ce-grpc-contract.md`](../specs/ce-grpc-contract.md).
