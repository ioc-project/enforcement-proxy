# 0048 — Proposed cooperative MasLab authorization adapter

**Status:** Proposed — 2026-11-13. An opt-in implementation for review, not an accepted deployment flavor or release commitment.
**Tracking:** `ijdf`.

## Context

MasLab provides native governance hooks that can hold delegation and tool requests. Its proposed response-release hook can hold replies before delivery. Cooperative callers need a reference-only decision interface without emulating an Envoy filter or introducing a policy engine into the runtime.

## Proposal

Add an optional private HTTP/mTLS adapter over the existing Go mediation core, CFN client and asynchronous audit delivery. Bind the source to its verified certificate and resolve canonical MAS/source/destination IDs from protected configuration. Accept activity references, a registered route and a decision deadline. Return correlated allow/deny decisions, with no forwarding or evidence-store reads.

Register `ioc.adapter=maslab` for the cooperative HTTP profile. Require the existing `ioc.transport=http` value to describe the protected operation, independently of the HTTP/mTLS authorization connection. A2A delegation, MCP tools and response delivery are HTTP-only in this contribution. CFN protobufs, persistence and policy ownership remain unchanged.

Stdio is excluded. Its separate [contract proposal](https://github.com/ioc-project/enforcement-proxy/issues/386) must not block review of this HTTP adapter. This Proposed ADR does not supersede accepted ADR 0031.

Keep the Python integration separate. Optional native MasLab library ownership is being discussed upstream and is not established by this endpoint. The proxy contribution must be testable without MasLab installed. A companion deployment and application adoption remain independent work.

## Consequences

Only an explicitly started adapter listens. Authentication is mandatory, failure posture is closed, and unsupported decisions deny. Audit records describe authorization, leaving application execution and response delivery unknown. The cooperative caller remains responsible for installing the hooks, freezing its candidate, publishing evidence and validating the response before proceeding.

This proposal does not amend the controller-managed installation requirements for existing adapters or claim external isolation, non-bypassability, semantic-check accuracy or production CFN qualification. See the [adapter contract](../specs/maslab-integration.md) for implementation boundaries and named validation.
