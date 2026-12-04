# 0025 — The AgentBridge mediates with SLIM alone, and containment stays optional

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted — 2026-09-02. **Confirms [0010](0010-slim-mediation-endpoint-flavor.md)'s
mediation argument against SLIM's shipped implementation** rather than against its documentation, and
**confirms [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md)'s optionality with
evidence** — the containment layer stays **off by default** and the AgentBridge is complete without
it. Adds no component and no flavor: the six-flavor set in [0007](0007-deployment-flavors.md) is
unchanged, as is
[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)'s coverage table. **Corrects
two claims in [0010] in place** — the moderator quote and the strength of the non-bypassability
assertion — without touching its filename, its title, or its argument. Does **not** change any
December bar. Closes `-9a2`; files `-t5u`; feeds `-02j.4` and `-8gt`.

> **Implementation clarification — 2026-09-17:** The source verification below is a dated investigation, not a claim about latest upstream releases. Relay feasibility does not establish live interoperability, subscription ACLs, transparent steering or non-bypassability. Those require versioned evidence; current state is in the SLIM specification.

## Context

[0023](0023-the-agentbridge-is-the-default-flavor.md) made the AgentBridge the default flavor and
December's lead deliverable. [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) put
an optional containment layer beside it and declared it **off by default**, on the argument that
mediation and containment are orthogonal. Both decisions rest on a premise neither of them verified:
that a first-class SLIM application really can terminate one session, read the plaintext, and forward
on a second, **using SLIM alone**.

The premise deserved checking rather than assuming, for a specific reason. If it were false — if
mediating an end-to-end-encrypted transport needed a kernel-enforced network boundary to constrain
where an agent could reach — then containment would not be an option beside the flavor. It would be a
**precondition of it**, and 0022's "off by default" would be wrong rather than merely conservative.
That is a load-bearing question to leave open under the lead deliverable.

There is a second reason, and it is the more uncomfortable one. [0010](0010-slim-mediation-endpoint-flavor.md)
argued from AGNTCY's published documentation, and that documentation has since been rewritten. One of
its quotations no longer resolves to any AGNTCY source at all (below). An architecture of record built
on a moving external document needs periodic verification against the thing itself, not against what
the thing said in July.

So the question was put to SLIM's and SHADI's shipped source, both Apache-2.0.

## Decision

**SLIM alone is sufficient to mediate SLIM. The containment layer stays optional and off by default,
exactly as [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) has it.** Nothing in
the mediation path requires `shadi_sandbox`, and no December bar rests on it.

The evidence, claim by claim:

| Claim | Verdict | Where |
|---|---|---|
| One SLIM application can hold many sessions at once | **Verified** | `crates/service/src/app.rs` — `create_session` is callable repeatedly; sessions live in a pool reachable by id |
| An endpoint holds that session's MLS keys and reads its plaintext | **Verified** | `crates/session/src/mls_state.rs` — `process_message(msg, direction)`, decrypt on `North`, encrypt on `South` |
| MLS membership is **per session**, so two sessions are two groups | **Verified** | `mls_settings: Option<MlsSettings>` on `SessionConfig` (`crates/session/src/session_config.rs`), exposed through the bindings |
| A moderator sees plaintext, so the group hub works | **Verified** | `crates/session/src/session_moderator.rs` — holds `MlsModeratorState`, subscribes to **both** the data and control channels, decrypts inbound |
| A plain group member **cannot** suppress a peer's message | **Verified** | Fanout is unconditional; membership changes are gated by the moderator, *not by the network*. There is no delivery veto in the protocol |
| Identity does not block a mediator from registering | **Verified** | `crates/session/src/session_controller.rs::verify_identity` — verifies **token validity**, not name entitlement |
| Someone already ships terminate-and-relay | **Verified** | `agntcy/slim-mcp-rust` → `mcp-proxy/src/proxy.rs`; and `agntcy/shadi` → `crates/agent_transport_slim/src/stdio_bridge.rs` |

The shape is legitimate rather than adversarial, and that is the whole result: a mediator that is a
member of group A and a member of group B, decrypting on A and re-encrypting on B, is doing what any
endpoint does. It never reads a session it is not in. [0010]'s claim that this is *"the one shape that
preserves the proxy's current features while respecting SLIM's security model"* survives verification
intact.

**Two limits are now stated rather than implied**, because both were folded into the phrase
"payload-blind at every network position" and neither is quite that absolute:

- **MLS is optional per session.** `Option<MlsSettings>` means genuinely absent when unset, and SLIM's
  own docs say so: *"MLS encryption is optional and independent of transport-layer TLS."* So
  "every network position is payload-blind" holds **when MLS is enabled**. Where a MAS runs without
  it, confidentiality is hop-by-hop TLS to the node and the node sees plaintext. This does not change
  the AgentBridge — it mediates by being an endpoint either way — and it does not revive
  [0010]'s rejected *"require MLS to be disabled"* alternative, which was rejected on the trade rather
  than on feasibility. 0010 already said MLS was optional; what is new is that it is verified in code.
- **Name entitlement is not enforced at the session layer.** Verification checks that an identity
  token is valid and that the header is signed by the claimed key. It does **not** check that the
  sender is entitled to serve a given `org/ns/service` name. This is what makes our steering work, and
  it is also the hole below.

## Consequences

- **[0010]'s moderator quotation is corrected in place, and the correction matters more than the
  citation.** That ADR quotes SLIM as saying a moderator may *"serve solely as a channel moderator"*
  rather than participate. A GitHub-wide search for that phrase now returns exactly one hit: our own
  ADR file. It was almost certainly accurate against pre-v1 AGNTCY docs and has been rewritten since.
  But the substantive problem is not the dead link — it is that **the current implementation
  contradicts the non-participation reading.** A moderator subscribes to the data channel and holds
  group keys. 0010's point (3) stands as an **admission-control** argument, which is what it was doing
  work as; the "need not participate" framing is retired. For our purposes this is good news, because
  the hub topology *wants* the moderator to read payloads.
- **The AgentBridge's non-bypassability drops from an assertion to a contingency, and that is filed
  rather than buried (`-t5u`).** [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md) says
  enforcement holds *"because the SLIM control plane refuses the alternative"*, and
  [`../architecture.md`](../architecture.md) rates the lead flavor **Strong**. Both need the controller
  to own who may subscribe to what — and `agntcy/slim` issue #1554 says the opposite of the current
  state: *"any service connected to a SLIM node can subscribe to any name without restriction… a
  misconfigured or malicious service could register subscriptions for names it should not own,
  potentially intercepting or disrupting traffic."* The controller-pushed subscription policy
  (#1550/#1554) is closed as `completed`, but the implementation could not be located. **Mediation is
  unaffected; only the rating is.** The wording in both documents becomes contingent until AGNTCY
  confirms where it shipped — and note the symmetry, because it is the honest way to hold this: the
  same missing ACL is *how we get in path* and *how someone else could*.
- **AGNTCY's own Channel Manager is plaintext-capable by default, which reframes `-02j.4`.** It
  connects to a node as an ordinary application and takes the same `create_session` +
  `invite_participant` path with `mls_enabled: true`; as moderator it holds `MlsModeratorState` and
  subscribes to the data channel. Strong inference from source rather than execution, but the path is
  unambiguous. The consequence for the confidentiality review is real: terminating MLS at the
  enforcement domain is **structurally similar to what SLIM already ships** in its own operator-run
  moderator, not a novel downgrade we introduce. That does not settle `-02j.4` — it removes its
  sharpest objection.
- **Containment narrows one bypass that mediation does not, which is an argument to recommend it
  rather than to require it.** An agent confined to the exit gate can only reach allow-listed hosts,
  so it cannot reach an **ungoverned SLIM node** either — the degradation row
  [`../architecture.md`](../architecture.md) lists as *"agent reaches a different SLIM instance"*.
  Marked as inference: it follows from the mechanism 0022 describes rather than from a tested
  configuration. It changes **no** coverage claim, produces **no** record, and makes nothing mediated.
  Read against the `-t5u` gap it is a genuine reason to deploy the layer, and this ADR deliberately
  does **not** convert that into a default. 0022's off-by-default stands; the argument is on the
  record for whoever revisits it.
- **The AGNTCY engagement's character changes, and its escalation rule does not (`-8gt`).** The
  December bar needs **no AGNTCY code**: every primitive the relay mode requires ships today, and
  AGNTCY's own `mcp-proxy` is a working precedent for the exact move. So the engagement is not a joint
  build. It is three answers — did the subscription ACL ship; can the controller steer an
  already-registered name, or must the caller be repointed; and which is normative on MLS, the shipped
  `Option<MlsSettings>` or the IETF draft's *"a producer MUST belong to an MLS group"* — plus a named
  contact and a breaking-change notice channel. The notice channel is the part with **no substitute**,
  as the corrected quotation above demonstrates: their documentation moved underneath our ADR and
  nothing told us. `P9`'s re-defer rule is untouched.
- **Two of [0022]'s stated limits need refinement, not reversal.** SHADI now ships a Windows backend
  (AppContainer plus ACL-based allow-lists and Job Objects), so *"Windows has no unprivileged kernel
  equivalent"* is over-broad as written — but its network control is all-or-nothing rather than a
  port-pinned exit gate, so 0022's **conclusion** that Windows containment is bypassable holds. And
  SHADI's own docs say *"network filtering on macOS remains all-or-nothing"*, which reads like a
  contradiction of our spec and is not: Seatbelt's `remote tcp` accepts only `localhost` or `*`, which
  is exactly enough to pin the exit gate. Both statements are true; the spec should say so, so a
  reviewer does not trip on it.
- **Nothing else about the AgentBridge changes.** Still a declared arrival mode, still terminating
  sessions on both sides, still the same shared core and two outbound contracts, still the same
  coverage boundary, still `allow` and `block` in December.
