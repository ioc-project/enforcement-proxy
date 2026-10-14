# 0042 - Observe correlation IDs travel as registered `extra` keys

**Status:** Accepted - 2026-10-14, by Rafael Silva. The registry is ours to allocate, so no CF team
approval is required; CEs must ignore keys they do not recognize (0031).
**Amends:** [0031](0031-slim-addressing-travels-as-registered-extra-keys.md) by allocating two keys.
Depends on [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md): the
values are provenance, never content.

## Context

The AGNTCY Observe SDK (`ioa_observe`) correlates the realtime events a client receives with
three IDs: the OTel trace and span, which the proxy already forwards to CF, and two optional ones:

- `message.id` pairs a protocol send with its receive (`a2a.message.*`, `mcp.message.*`).
- `fork.id` groups fan-out activity.

The proxy read only trace and span, so a CE reasoning over the submit could not tell which message
or fan-out branch an activity was, even though the sender had recorded both on the wire.

## Decision

Allocate two registry keys, both valid on every transport:

| Key | Source on the wire | Value grammar |
|---|---|---|
| `ioc.observe.message_id` | A2A `message.messageId` (REST) or `params.message.messageId` (legacy JSON-RPC); MCP JSON-RPC `id` (string or number, stringified) | opaque string, 1-256 bytes, valid UTF-8, no control characters |
| `ioc.observe.fork_id` | A2A `metadata.observe.fork_id`; MCP `params._meta.fork_id` | same |

Rules:

1. Both are optional. Absent, `null` and empty values omit the key.
2. A present but malformed value (wrong type, control characters, over 256 bytes) rejects the
   request like a malformed traceparent, rather than forwarding or silently dropping it.
3. A2A bodies that carry the carrier under both `message.metadata` and `params.metadata` must agree
   on trace, span, message ID and fork ID; otherwise the activity is ambiguous and rejected.
4. LLM routes have no body carrier and produce neither key.
5. Trace and span still select the activity. These keys never replace them.

## Consequences

- No proto, database or audit schema change: `extra` is already persisted with the record.
- CEs must ignore keys they do not recognize (0031), so deployed CEs are unaffected.
- A CE that wants to use the keys can do so without a coordinated release.
- `slim.message.*` remains uncovered; the SLIM relay is retired (0041).
