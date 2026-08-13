# 0004 — The Cognition Engine is an out-of-process gRPC service

**Status:** Accepted · **Naming superseded** 2026-08-13 by
[0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) — the contract below
is now `ioc.cf.enforcement.v1` and its submit RPC is `GetDisposition`; `ioc.ce.v1` and `Evaluate` are
kept here as the historical record · **Chain orchestration and the CE fail-mode superseded** 2026-08-13
by [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) — **CF** dials the CEs, so
the proxy holds no CE connection, no registry and no chain. The process-boundary and polyglot rationale
below stands.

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
  *(Superseded by [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md): the proxy
  holds no CE connection, so what it sees is a **CF** error — which is what
  [0012](0012-the-proxy-only-applies-it-never-decides-locally.md)'s degraded-path rules already assume.)*
- **Independent build & release** and **polyglot** CEs (any language with a gRPC stack).
- **Clean repo boundary** — a CE depends only on the generated contract package.
- Chain orchestration, admin, and filter handling stay proxy-side. See
  [`../specs/enforcement-contract.md`](../specs/enforcement-contract.md).
  *(**Chain orchestration** superseded by
  [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) — it is CF's, not ours.
  Admin and filter handling remain proxy-side.)*
