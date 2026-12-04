# 0042 - Observe correlation IDs travel as registered `extra` keys

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted - 2026-10-14, by Rafael Silva. The registry is ours to allocate, so no CF team
approval is required; CEs must ignore keys they do not recognize (0031).
**Amends:** [0031](0031-slim-addressing-travels-as-registered-extra-keys.md) by allocating three keys.
Depends on [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md): the
values are provenance, never content.
**Amended:** 2026-10-14, same day, by Rafael Silva: adds `ioc.observe.session_id`.
**Amended:** 2026-10-20, by Rafael Silva: adds `ioc.observe.event_id` and `ioc.observe.precall_event_id` (see the sections at the end).
**Amended:** 2026-10-21, by Rafael Silva: withdraws `ioc.observe.precall_event_id` (last section).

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
| `ioc.observe.session_id` | A2A `metadata.observe.session_id`; MCP `params._meta["session.id"]` (flat, dotted key; `tools/call` carries it, control traffic without `_meta` does not) | same |

Rules:

1. All are optional. Absent, `null` and empty values omit the key.
2. A present but malformed value (wrong type, control characters, over 256 bytes) rejects the
   request like a malformed traceparent, rather than forwarding or silently dropping it.
3. A2A bodies that carry the carrier under both `message.metadata` and `params.metadata` must agree
   on trace, span, message ID, fork ID and session ID; otherwise the activity is ambiguous and
   rejected.
4. LLM routes have no body carrier and produce none of the keys.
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

## Amendment 2026-10-20: `ioc.observe.event_id`

OXP now serves a pull interface for realtime events (`GET /api/v1/realtime/events/{event_id}`,
`/spans/{span_id}/events`, `/sessions/{session_id}/events`). A span can hold several events, so the
OXP owners ask for the event ID rather than the span as the key a CE reads. The Observe SDK already
writes its `event.id` into the carrier, flat and dotted like the session ID, and the proxy ignored it.

Allocate one more key, valid on every transport:

| Key | Source on the wire | Value grammar |
|---|---|---|
| `ioc.observe.event_id` | A2A `metadata.observe["event.id"]` (REST or legacy JSON-RPC shape); MCP `params._meta["event.id"]` (flat, dotted key) | same as the other `ioc.observe.*` keys |

The rules above apply unchanged: optional, absent, `null` and empty omit the key, a malformed value
rejects the request, two A2A carriers must agree, LLM routes have no carrier and produce nothing, the
value is sender-asserted and never replaces trace and span.

What the value names: the carrier `event.id` is the ID of the `a2a.message.sent` / `mcp.message.sent`
event of the send (Observe SDK 1.0.56 and 1.0.57). The pre-call `tool.started` event that holds the
input is its child: its `event.parent.id` (`correlation.parent_event_id` in the OXP realtime API) is
this ID, and it sits on the span the traceparent carries. Its own ID is not on the wire, and
`GET /api/v1/realtime/events/{event_id}` with this key returns the `*.message.sent` event without
`data.input`. A CE therefore pairs the key with the span: it reads
`GET /api/v1/realtime/spans/{span_id}/events?event_types=tool.started`, selects the event whose parent is
`event_id`, and validates trace, span, session and type before using its input. Checked against the
local NOA stack on 2026-10-20 (one A2A and two MCP `tools/call` submits, each span holding exactly one
`tool.started` whose parent equals the carrier `event.id`; the audit body the Envoy captured carries the
field). `tools/list` carries it too, and `server/discover` does not, so the key is absent there. LLM
routes have no carrier, so only a change in the SDK or a new carrier could give them an event ID.
The key keeps the SDK's meaning, so a different carrier key for the pre-call event would need its own
amendment.

## Amendment 2026-10-20 (second): `ioc.observe.precall_event_id`

`ioc.observe.event_id` names the `*.message.sent` event, so a CE needs the span to find the event that
holds the input. A change in the Observe SDK makes the carrier also hold the ID of that pre-call event,
under a key of its own, so the CE can read it directly and exactly.

Allocate one more key, valid on every transport:

| Key | Source on the wire | Value grammar |
|---|---|---|
| `ioc.observe.precall_event_id` | A2A `metadata.observe["precall.event.id"]` (REST or legacy JSON-RPC shape); MCP `params._meta["precall.event.id"]` (flat, dotted key) | same as the other `ioc.observe.*` keys |

The rules above apply unchanged, including two A2A carriers having to agree. The two event keys are
independent and permanent: `ioc.observe.event_id` keeps naming the `*.message.sent` event of the send,
`ioc.observe.precall_event_id` names the pre-call event that holds the input, and the proxy sends each
when the carrier has it. An SDK that predates the new carrier key sends only the first, so a CE reads
the pre-call event directly when the second is there and otherwise pairs the first with the span. LLM
routes have no carrier and produce neither. The value is sender-asserted: the CE confirms the event it
reads against the submitted trace and span, session and type, and a mismatch is missing context, not a
match.

Status: the proxy reads and forwards the key. The SDK that emits it is a patch in review outside this
repository and is not released, so no verified run carries the key yet; verify it end to end, with the
event read back from OXP, before relying on it.

Withdrawn on 2026-10-21: see the last section. This section stays as the record of the decision.

## Amendment 2026-10-21 (third): `ioc.observe.precall_event_id` withdrawn

The key allocated on 2026-10-20 is removed from the registry and from every sender. The SDK patch that
would have carried `precall.event.id` (agntcy/observe#143, and the LLM header in #145) was closed, and
the released Observe SDK 1.0.58 does not send it: the A2A carrier holds the `tool.started` ID as
`tool.event.id` and the MCP carrier holds none. The key would therefore never be present.

It is also not needed. On the local NOA stack on 2026-10-21 (proxy main a044508, Observe SDK 1.0.58, the
published policy-ce) the CE blocked an A2A message and an MCP `tools/call` that carried a test secret
using only `ioc.observe.event_id`; the `extra` it received held the event ID, message ID and session ID.
With that SDK `GET /api/v1/realtime/events/{event_id}` of the `*.message.sent` event returns the content,
so the statement in the section above that this read returns the event without `data.input` describes the
SDK versions it names and does not hold for 1.0.58. LLM routes are unchanged: a CE resolves them by
`span_id`.

What changed:

- The Envoy A2A and MCP context readers no longer read `precall.event.id`. A carrier that holds it is
  ignored, so a malformed value no longer rejects the request.
- The SHADi verifier request, the SHADi host socket request, the SLIM MCP host and the demo no longer
  carry `precall_event_id`. Both request decoders refuse unknown fields, so the host, verifier and demo
  images change together. The NOA demo still publishes its pre-call `tool.started` to OXP, where a CE reads
  it by span; only its ID stopped travelling to CF.
- `ioc.observe.precall_event_id` is no longer a registered key, so an `extra` that carries it is
  rejected like any unregistered key.

`ioc.observe.event_id` is unchanged. If a released SDK later carries a pre-call event ID, that is a new
amendment with its own evidence, not a revert of this one.
