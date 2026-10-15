# 0042 - Observe correlation IDs travel as registered `extra` keys

**Status:** Accepted - 2026-10-14, by Rafael Silva. The registry is ours to allocate, so no CF team
approval is required; CEs must ignore keys they do not recognize (0031).
**Amends:** [0031](0031-slim-addressing-travels-as-registered-extra-keys.md) by allocating three keys.
Depends on [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md): the
values are provenance, never content.
**Amended:** 2026-10-14, same day, by Rafael Silva: adds `ioc.observe.session_id`.
**Amended:** 2026-10-15, by Rafael Silva: a model request carries the session in an HTTP header.

## Context

The AGNTCY Observe SDK (`ioa_observe`) correlates the realtime events a client receives with
the OTel trace and span, which the proxy already forwards to CF, and three optional IDs:

- `message.id` pairs a protocol send with its receive (`a2a.message.*`, `mcp.message.*`).
- `fork.id` groups fan-out activity.
- `session.id` names the OXP session the activity belongs to. It is not derivable from the trace
  ID: the SDK names sessions `<application>_<uuid>`. The CE/CF/OXP integration document
  (`ioc-cognition-engines`, `architecture-docs/ce-cf-oxp-integration.md`, section 1.1 and Open
  Item 2) lists `session_id` among the metadata a CE needs to query OXP.

The proxy read only trace and span, so a CE reasoning over the submit could not tell which message,
fan-out branch or session an activity was, even though the sender had recorded all three on the wire.

## Decision

Allocate three registry keys, all valid on every transport:

| Key | Source on the wire | Value grammar |
|---|---|---|
| `ioc.observe.message_id` | A2A `message.messageId` (REST) or `params.message.messageId` (legacy JSON-RPC); MCP JSON-RPC `id` (string or number, stringified) | opaque string, 1-256 bytes, valid UTF-8, no control characters |
| `ioc.observe.fork_id` | A2A `metadata.observe.fork_id`; MCP `params._meta.fork_id` | same |
| `ioc.observe.session_id` | A2A `metadata.observe.session_id`; MCP `params._meta["session.id"]` (flat, dotted key; `tools/call` carries it, control traffic without `_meta` does not); LLM routes: the `x-observe-session-id` request header | same |

Rules:

1. All are optional. Absent, `null` and empty values omit the key.
2. A present but malformed value (wrong type, control characters, over 256 bytes) rejects the
   request like a malformed traceparent, rather than forwarding or silently dropping it.
3. A2A bodies that carry the carrier under both `message.metadata` and `params.metadata` must agree
   on trace, span, message ID, fork ID and session ID; otherwise the activity is ambiguous and
   rejected.
4. LLM routes have no body carrier, so they produce no message or fork ID. The session, when the
   sender provides it, travels in the `x-observe-session-id` request header and is validated like the
   body carriers: a repeated or malformed header rejects the request, an absent one omits the key.
   Other routes ignore the header.
5. Trace and span still select the activity. These keys never replace them.
6. The values are asserted by the sender, exactly like the traceparent. `ioc.observe.session_id` is
   a pointer for locating the OXP session, never an authorization input and never evidence on its
   own. A CE that uses it must confirm it against OXP, by resolving the session of the event OXP
   holds for the submitted trace and span and comparing; a mismatch or an unresolvable reference is
   missing context, not a match.

## Consequences

- No proto, database or audit schema change: `extra` is already persisted with the record.
- CEs must ignore keys they do not recognize (0031), so deployed CEs are unaffected.
- A CE that wants to use the keys can do so without a coordinated release.
- CF may copy `ioc.observe.session_id` into the typed `EvaluateRequest.session_id` of `ce.proto`
  without any change to `enforcement.proto`. A typed field in `GetDispositionPayload` is not
  proposed.
- `ioc.observe.session_id` is an interim bridge. Once the OXP pull interface
  (`cisco-eti/ioc-scaling-oxp#38`) can filter events by trace and span, a CE can read the session
  from OXP itself, which does not depend on a value the sender chose. Revisit the key then.
- `slim.message.*` remains uncovered; the SLIM relay is retired (0041).
