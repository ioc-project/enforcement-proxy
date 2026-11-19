# 0049 — Proposed stdio transport for MasLab MCP tools

**Status:** Proposed — 2026-11-13. Requires maintainer and CF/CE agreement before merge or adoption.
**Tracking:** [Issue #386](https://github.com/ioc-project/enforcement-proxy/issues/386), Beads `ra6u`.

## Context

The cooperative HTTP adapter in [0048](0048-proposed-maslab-authorization-adapter.md) authorizes HTTP operations. An MCP tool can instead run over stdio. The HTTPS authorization request does not make that protected operation HTTP. The accepted transport vocabulary in [0031](0031-slim-addressing-travels-as-registered-extra-keys.md) does not register stdio.

## Proposal

Amend ADR 0031 by registering `ioc.transport=stdio` only when `ioc.adapter=maslab` and `ioc.item.kind=tool_call`. Permit that carrier on exact MasLab MCP tool routes and requests. Continue rejecting it for delegation, response delivery, missing or other adapter profiles, and other item kinds. Existing HTTP and SLIM validation remains unchanged.

The cooperative caller declares the configured protected operation transport. It remains responsible for trusted routing, evidence publication, execution and delivery. The proxy authorizes activity references over its existing private HTTP/mTLS interface; it does not execute stdio tools or carry their input/output.

## Agreement and validation

This is a proposed shared-contract extension. Maintainer and CF/CE agreement is required before merge or adoption. Local registry, serialization and adapter tests cannot establish deployed consumer interpretation or semantic-policy accuracy. This Proposed ADR does not supersede accepted ADR 0031 or gate the separate HTTP-only adapter.

## Consequences

Stdio tool operations can be represented without mislabelling them as HTTP. No CFN protobuf changes, new policy engine, storage, forwarding path or deployment changes are proposed. Unsupported combinations are rejected before CF submission.
