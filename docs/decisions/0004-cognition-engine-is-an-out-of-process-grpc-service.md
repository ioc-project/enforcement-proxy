# 0004 — The Cognition Engine is an out-of-process gRPC service

**Status:** Accepted

## Context

Policy evaluation needs to evolve independently of the proxy, potentially in other languages,
without risking the proxy's stability. The proxy applies dispositions; Cognition Engines decide
them ([0001](0001-mediation-and-disposition-at-the-mas-boundary.md)), so the boundary between the
two has to be a process boundary rather than a code boundary.

## Decision

A **Cognition Engine (CE) is a standalone gRPC service**, not code that runs inside the proxy. It
is reached **through the Enforcing Cognition Fabric APIs** — the proxy submits an
`L9 messages / tool calls` item and receives a `Disposition`; it does not host CE logic. The
versioned `ioc.ce.v1` contract (`Evaluate`, `GetInfo`) is the wire form beneath that tier, and the
proto is committed so any CE can generate or vendor it.

The full submitted-item and `Disposition` message shapes are **not yet specified** — see
[`../discussions.md`](../discussions.md) and `ioc-scaling-enforcement-proxy-2my`.

## Consequences

- **Process & crash isolation** — a CE failure is a gRPC error the proxy's fail-mode logic
  resolves, never a proxy crash.
- **Independent build & release** and **polyglot** CEs (any language with a gRPC stack).
- **Clean repo boundary** — a CE depends only on the generated contract package.
- Chain orchestration, admin, and filter handling stay proxy-side. See
  [`../specs/ce-grpc-contract.md`](../specs/ce-grpc-contract.md).
