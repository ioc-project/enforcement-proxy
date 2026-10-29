# 0033 — Content availability and item identity before enforcement

**Status:** **Superseded by [0036](0036-cfn-enforcement-contract-v1.md)** — recorded 2026-10-29
by Jean. Proposed 2026-09-17 (owner: Jean and Rafael, jointly with CF) and never accepted.
**Would have amended:** [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)
and clarified [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md).
[Accepted ADR 0036](0036-cfn-enforcement-contract-v1.md) selected this ADR's direct-input path
on 2026-09-18, then replaced that selection on 2026-10-02 with application OTel activity
references and CASA/OXP lookup. The alternatives below are historical only; the current
target and pre-decision evidence requirements are in 0036 and the enforcement specification.
Tracking items `-2my.3` and `-2my.4` closed on 2026-10-28; remaining CF agreements are in `-2my.1`.

## Context

The published request carries references and registered addressing metadata, not content.
The proxy currently emits no content to CF ingestion. An address-based policy can use those
references, but content-aware policy needs the exact held message or tool call before deciding.
An emit that starts only after apply cannot satisfy a decision call waiting for that emit.
`trace_id` identifies a conversation and cannot uniquely select concurrent items within it.

## Proposed decision

Prefer a bounded, typed content-bearing decision request with an immutable item identifier.
CF remains responsible for context resolution and CE orchestration. This requires CF agreement,
a compatible schema rollout, a maximum size and privacy contract; it is not implemented or
permitted through the existing `extra` map. Addressing keys must never smuggle message content.

If CF retains reference-only submission, the alternative is a pre-decision ingestion operation
that makes the item addressable before `GetDisposition`. Specify the producer and require an
acknowledgement meaning indexed/resolvable, not merely accepted into a queue. An asynchronous
producer is possible only if it starts before the decision wait and has explicit bounded failure
semantics. Full observability tracing and post-apply evidence are separate from this input path.

```mermaid
sequenceDiagram
    participant A as Adapter
    participant C as CF
    participant E as CE
    participant U as Upstream
    participant J as Audit journal
    A->>A: Hold complete item; assign item ID
    alt Preferred proposal: content-bearing submit
        A->>C: Decide(item ID, bounded content, identity)
    else Reference-only alternative
        A->>C: Ingest item with item ID
        C-->>A: Indexed/resolvable acknowledgement
        A->>C: GetDisposition(item ID, references)
    end
    C->>E: Evaluate exact item and context
    E-->>C: Verdict
    C-->>A: Disposition bound to item ID
    alt Allow
        A->>U: Forward unchanged
    else Block or fail-closed
        A->>A: Explicit denial; no upstream call
    end
    A-->>J: Final evidence, asynchronous
```

## Acceptance before adoption

- Agree a stable item ID (UUIDv7 is the existing proposal), minted once per logical item;
  decision retries reuse it, distinct items do not. Do not equate an audit UUID or trace ID with
  the CF item key without an explicit mapping.
- Bind identity, destination and content to the item; state validation and replay semantics.
- Define one end-to-end decision deadline including any ingestion/indexing wait, CF and its CEs.
  Missing content, unavailable CF and deadline expiry produce distinguishable failures.
- Keep fail-closed by default. Do not retry upstream execution merely because a decision RPC or
  audit append is retried; application execution idempotency is a separate contract.
- Specify cancellation, payload bounds, retention, access control and redaction separately for
  decision input and audit capture. Redacted audit bytes need not be suitable policy input.
- Demonstrate two concurrent items in one trace receiving decisions for their own content.

## Consequences

Relay, journal and transport lifecycle development can continue against the published contract
using metadata policies and test fixtures. Content-aware enforcement remains unproven until this
agreement and its integration test land. A new input path must explicitly reconcile the current
one-contract December commitment; it must not be introduced as an undocumented third fabric API.
