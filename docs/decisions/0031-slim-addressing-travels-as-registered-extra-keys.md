# 0031 — SLIM addressing travels as registered `extra` keys, not as typed fields

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-09-15. Settles `ioc-scaling-enforcement-proxy-02j.5` on the first of the
two routes that bead records, and completes the half of
`ioc-scaling-enforcement-proxy-2my.7` that shipped without its governance — the key registry.
**Amends [0010](0010-slim-mediation-endpoint-flavor.md)**, whose consequences established that the
Enforcement contract *needs* a transport discriminator without saying how one travels. **Depends on
[0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)** and does not weaken
it: addressing is not content. Naming follows
[0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md). Removes one of
`ioc-scaling-enforcement-proxy-2my.1`'s nine blockers and unblocks
`ioc-scaling-enforcement-proxy-02j.1`.

> **Implementation clarification — 2026-09-17:** The registry is accepted. Current client code rejects unknown key names but does not enforce required transport/value grammars; the earlier enforcement wrapper omits metadata. Local registry tests do not prove remote CE MUST-ignore behavior. Implementation gaps are tracked by -3af and -slj; they do not weaken this ADR.

> **Validation correction — 2026-09-18:** The `3af` implementation gap described in the
> September 17 note is resolved. The CF client now validates required transport metadata and
> registered value grammars, and the earlier metadata-omitting wrapper has been removed.
> Local validation failures reject the interaction even under `fail_open`. The `slj` item-kind
> correction is recorded below. These changes do not establish remote CE MUST-ignore behavior;
> the current registry and validation contract live in the enforcement specification.

## Context

CF published `ioc.cf.enforcement.v1` on 2026-08-21. It is vendored in
[`../../backend/go.mod`](../../backend/go.mod) and
[`../../backend/pkg/cfenforcement/client.go`](../../backend/pkg/cfenforcement/client.go) already
calls `Enforcement.GetDisposition` against the generated stubs. That changes the question this
decision answers. It is no longer *"what should the contract carry?"* but *"what do we do about a
published contract that does not carry it?"*

`GetDispositionPayload` is HTTP-shaped: `mas_id`, `source_agent_id`, `destination_agent_id`,
`trace_id`. Since [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) and
[0023](0023-the-agentbridge-is-the-default-flavor.md) the **AgentBridge** is the default flavor and
December's lead deliverable, and [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
settles it as Go. Its relay submits items that arrive over SLIM, and none of what a CE would need to
reason about them is expressible in those four fields: there is no way to tell an HTTP mediation from
a SLIM one, no room for name triples or session identity, no channel name, no L9 episode URN, and no
field distinguishing a tool call from an agent-to-agent message. `-02j.5` has said so since
2026-07-30.

One thing *did* land that did not exist when that bead was written: `map<string, string> extra = 1`,
carrying the comment *"Extra metadata envelope (TBD)"*. This is the `-2my.7` proposal, and it shipped
in its **weaker half**. That proposal was explicitly *"a single generic `str: str` map, governed by a
written key registry"*, and it named this exact use — *"the transport discriminator and SLIM
addressing (`-02j.5`) … travel as registered keys."* The map arrived; the registry did not. So the
envelope is on the wire in precisely the state
[`../specs/enforcement-contract.md`](../specs/enforcement-contract.md) calls *"unspecified rather than
flexible"*, and the risk that spec names — *"a generic map on a cross-team contract tends to become an
untyped side channel that each CE reads differently"* — is live rather than hypothetical.

`-02j.5` therefore records two routes with different costs:

- **(a) Registered keys in `extra`.** No CF schema change. Available today. Untyped.
- **(b) First-class typed fields.** Typed and self-describing. A change request against a **published**
  `v1`.

The asymmetry between them is not a matter of taste. Adding a field to a published contract is a
compatibility question owned by another team on no date we control; writing a registry is a file in
this repository. The spec already says as much of the registry — *"ours alone,"* *"writable today,"*
*"the one item on this list that nothing external gates."*

What is **not** in scope here: `workspace_id` (`-2ex`), `mediation_item_id` (`-2my.3`), and the
deciding CE's identity (`-2my.1`) are also absent from the shipped payload. They are not addressing,
this decision does not route them through `extra`, and they stay owed by CF.

## Decision

**The transport discriminator, the item kind, SLIM addressing, and the L9 episode URN travel as
registered keys in `extra`. No field is promoted to first-class in `v1`.**

Three rules govern the envelope, and they land **with** this decision rather than after it. They are
the three items `-2my.7` still owed, and none is optional:

1. **The registry lives in [`../specs/enforcement-contract.md`](../specs/enforcement-contract.md),
   owned by this repository, changed by pull request.** Every allocated key is listed with its owner,
   meaning, value grammar, and status.
2. **An unregistered key is a defect.** A proxy that sends one, and a CE that allocates one
   unilaterally, are both wrong. Allocation is a pull request against that table.
3. **A CE MUST ignore an unrecognised key.** It may not infer meaning from one, and it must not fail
   the item because of one. This is what makes the registry additive rather than a lockstep version.

Two constraints on what may travel this way:

- **Keys carry addressing and provenance, never content.** 0011 settled that the submit is
  reference-only and CF resolves content from what it has already ingested. A key whose value carries
  a message body, tool arguments, or any part of the payload is a defect, not an extension. `extra` is
  not a loophole in 0011.
- **A value is a flat string with a stated grammar.** Nesting a JSON document inside a value is
  forbidden: it re-creates the untyped side channel one level down, where the registry cannot see it.

**`ioc.transport` is required on every submit, from every flavor** — including the HTTP ones, which
send `http`. A discriminator that is present only when it is `slim` does not discriminate: a CE cannot
tell HTTP from a SLIM adapter that forgot to set it.

**Route (b) remains the target and becomes a change request, not a blocker.** When CF extends `v1` or
opens a `v2`, these keys migrate to typed fields and their registry rows move to *superseded by field
N*. The migration is mechanical precisely because the registry states each grammar.

### Rejected

- **Wait for typed fields (route (b) alone).** It makes the default flavor's December deliverable
  depend on another team's schedule for a contract they have already shipped. `-02j.1` is dated
  2026-11-27 and `-02j.5` is already overdue.
- **A second RPC carrying transport-specific submits.** Two submit paths for one decision, and
  [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md)'s one-contract-one-job
  rule argues against it. It also doubles what every flavor implements.
- **A typed message serialized into one `extra` value.** Keeps the appearance of typing while putting
  the real schema outside both the proto and the registry.

## Consequences

**The AgentBridge is unblocked, and so is part of the contract reconciliation.** `-02j.1` can be built
against a contract that exists. `-2my.1` loses one of its nine blockers — which is worth stating to
its assignee rather than leaving to be discovered, because it shortens a critical-path bead owned by
someone else.

**The untyped-side-channel risk is now owned rather than merely noted.** This decision chooses the
option the spec warned about, so the mitigations are part of the decision: the registry above, the
MUST-ignore rule, and a unit test for it in `pkg/cfenforcement`. If the registry drifts out of date,
this ADR has failed rather than merely aged.

**Every flavor gains a small obligation, and one of them exposed a defect.** The Envoy filter adapter
now sends `ioc.transport=http`, fixed in the adapter rather than configured, because that adapter only
ever mediates HTTP. `ioc.item.kind` could **not** be wired the same way, and the reason is worth
recording: the route table's existing `item_kind` field is deployment-supplied free text validated
only for non-emptiness, and the one shipped sample
(`deployments/compose/enforcement-proxy-runtime/sidecar-spec.yaml.sample`) sets it to `http` — a
transport name where this registry promises an item kind. Deriving the key from that field would have
sent CEs wrong data on day one. Adapters therefore set `ioc.item.kind` explicitly until the route
table's vocabulary is settled and the sample corrected, tracked separately. **This is a pre-existing
defect that this decision surfaced rather than caused**, and it is the kind of thing a registry is
supposed to catch.

> **Implementation update — 2026-09-18:** The `slj` gap described above is resolved:
> Envoy route `item_kind` is validated as `l9_message | tool_call`, the sample uses
> `tool_call`, and the shared core derives `ioc.item.kind` from canonical metadata.
> Legacy `http` values are rejected and require an explicit configuration migration.
> SLIM protocol-specific audit labels retain their explicit registered mapping.
>
> **Identity/validation update — 2026-09-18:** Envoy now binds configured CF subjects to a
> validated downstream certificate URI SAN and the resolved upstream cluster; an explicit local
> plaintext exception is documented in the deployment guide. Local metadata errors reject even
> under `fail_open`. Unit tests and an opt-in real Envoy TLS/routing fixture cover mismatches;
> this does not establish production CF/CE behavior or network-wide non-bypassability.

**CEs parse strings.** A CE reasoning about reach reads a name triple out of a string rather than a
structured message, and gets no compile-time help. The grammar is stated once in the registry so that
every CE parses it the same way; this is a real cost of route (a) and the main thing route (b) buys
back.

**This does not widen any coverage boundary.** [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)
is untouched: agent-to-LLM HTTPS remains outside the AgentBridge's boundary, and a key describing a
call is not a claim to mediate it. Nor does it settle the group-channel topology — `ioc.slim.channel`
is allocated because the registry should not need reopening in January, but the December bar is
point-to-point and SLIMRPC only (`-02j.2`).

**The six-flavor set, the three adapters, and the two outbound contracts are unchanged.** This
decision places data inside an existing field on an existing contract. It changes no count.
