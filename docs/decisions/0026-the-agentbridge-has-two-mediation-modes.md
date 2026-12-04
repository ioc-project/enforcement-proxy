# 0026 — The AgentBridge has two mediation modes: the relay ships in December, the Hosted AgentBridge comes after

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted — 2026-09-02. **Adds a mode, not a flavor** — the six-flavor set in
[0007](0007-deployment-flavors.md) is unchanged, and [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)'s
**three** mediation adapters stay three. Extends the AgentBridge that 0021 named, on the verification
[0025](0025-the-agentbridge-mediates-with-slim-alone.md) supplied. **Not in December** — the bar
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) narrowed and the order
[0023](0023-the-agentbridge-is-the-default-flavor.md) set are both untouched, and the 2026-12-15 date
does not move. Leaves [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)'s
coverage boundary where it is. **Adds dependency `P11`** on AGNTCY publishing an extension point it
does not publish today. Closes `-gql`; files `-02j.8`. · **The "second, weaker input" to `-02j.3`
became the actual state** 2026-09-07: [0027](0027-the-agentbridge-runs-natively-in-rust.md) chooses
**native Rust** and [0028](0028-rust-is-the-data-plane-language.md) puts the whole data path there,
so the hosted mode could link the core into AGNTCY's Rust process directly rather than across an FFI
boundary. This ADR is **not** reopened and nothing about the hosted mode's standing changes: it is
still **after December**, still gated on `P11`/`-02j.8`, still **cooperative** so its
non-bypassability is *none by design*, and containment is still a **precondition** of it. The relay
remains the mode every other claim refers to. Body unedited.

**Language placement amendment — 2026-09-10:** [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
supersedes the native-Rust placement recorded above. The hosted mode no longer assumes an in-process
Rust core; its sequencing and dependency remain unchanged.

**Current topology clarification — 2026-11-18:** [0041](0041-shadi-sender-verifier-replaces-slim-relay.md)
replaces the relay with trusted sender hosts; hosted mode remains deferred.
[0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) postpones SHADi and selects
AgentBridge on OpenShell for December. The title and original sequencing below remain historical.

## Context

[0025](0025-the-agentbridge-mediates-with-slim-alone.md) settled that the relay works with SLIM alone.
It also restated what the relay costs: terminating MLS means governed traffic is end-to-end encrypted
between each agent and the **enforcement domain** rather than between the agents themselves. That is
the trade under security review as `-02j.4`, and it is the one thing about the flavor that an operator
may refuse.

There is a second shape that does not pay it, and the reason it exists is that AGNTCY already ships a
component sitting exactly where we would want to stand. **SHADI's `agentbridge`** publishes an agent
onto SLIM as an A2A service and coordinates handoffs and delegation between agents. To do that it is
itself a first-class SLIM endpoint, which means **it already holds the A2A payload in plaintext**, at
the A2A layer, above MLS. A MAS already running it could be mediated **in-process, at that point** —
submit the item, apply the `Disposition`, write the record — with no second session and no
re-encryption into a second MLS group.

**This is not [0010](0010-slim-mediation-endpoint-flavor.md)'s rejected fourth alternative, and the
difference is the whole reason it is viable.** 0010 rejected *"an enforcement hook inside the SLIM
data-plane node"* because MLS leaves the payload opaque **at a routing node**, so such a hook buys
metadata enforcement only. The hook considered here is in a different place entirely: inside a
legitimate **session endpoint**, above MLS decryption, where the plaintext already is. 0010's
rejection was about position, not about hooks, and it stands where it was aimed.

What does not exist is the seam. Verified in `agntcy/shadi` (Apache-2.0):

- `AgentBridgeExecutor` (`crates/agentbridge_cli/src/commands/register.rs:148`),
  `AgentBridgeRequestHandler` (:261) and `LiveA2ATaskAdapter`
  (`crates/shadi_mas/src/experiments/mod.rs:92`, in an `experiments` module) all exist.
- `AgentBridgeRequestHandler` is structurally ideal — it sits above `DefaultRequestHandler`, sees
  every A2A method, and already demonstrates selective override. But it is a **private struct in a
  binary crate**, not a published extension point. There is no interceptor or middleware chain; there
  are pluggable *traits* you supply an implementation of (`CliAdapter`, `MessagingAdapter`,
  `TaskAdapter`, `ToolAdapter`) and the upstream `a2a-rs` `RequestHandler` / `AgentExecutor`.
  Implementing the latter ourselves would not be *extending* `agentbridge`; it would be replacing it.
- **SLIM itself offers nothing either.** Everything matching `interceptor` / `middleware` / `hook` in
  `agntcy/slim` is tonic/tower transport middleware — where the payload is already ciphertext — or
  Helm hooks, or codegen. `crates/session/src/traits.rs`'s `MessageHandler` is the right *shape*, and
  `missing_acks_for` / `participants_list` are precisely the L9 acknowledgement primitives
  [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md) needs. But every concrete layer sits in a
  private module and the stack is assembled internally by `SessionBuilder`, with no registration API.

So the shape is sound and the mechanism is absent. That is a target, not a deliverable.

## Decision

**The AgentBridge has two mediation modes.** Both submit over `ioc.cf.enforcement.v1` and apply a
`Disposition`; they differ in where the adapter stands and what it therefore costs.

- **Relay** — terminate a session on each side and republish, per
  [0010](0010-slim-mediation-endpoint-flavor.md). **The default mode, and the December bar** —
  point-to-point and SLIMRPC, `allow` and `block`.
- **Hosted AgentBridge** — run the mediation core **in-process inside AGNTCY's `agentbridge`**, at the
  `RequestHandler` / `AgentExecutor` seam, paired with SHADI's sandbox. **After December**, and gated
  on AGNTCY publishing that seam as a stable extension point (`P11`, `-02j.8`).

**This is a mode, not a seventh flavor.** It mediates the same transport, in the same enforcement
domain, over the same contract. **Factual clarification — 2026-09-17:** deployment flavor count
does not count contract implementations. The shared core in 0021/0030 avoids duplicating the
submit/apply loop; each adapter still needs transport-specific conformance evidence.

**Arrival gains a third value.** [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)
distinguishes **transparent** arrival (Envoy filter adapter, supervisor adapter — the agent addresses
the real peer and is redirected) from **declared** arrival (the AgentBridge — the destination name
resolves to the bridge). The hosted mode is neither: nothing is redirected and nothing resolves to us,
because we are already inside the process that was addressed. Call it **hosted** arrival.

**The load-bearing analysis is what the hosted mode does to 0021's own separation table.** That table
separated our AgentBridge from SHADI's `agentbridge` row by row. In the hosted mode three rows survive
and two collapse — and the ADR is worth taking mostly to say which:

| | Relay | Hosted |
|---|---|---|
| **Position** | Between two agents | **Inside** one agent's bridge |
| **Cardinality** | Per enforcement domain | **Per agent** — an agent not running SHADI's `agentbridge` is unmediated |
| **Relationship to policy** | Applies it | **Both subject and applier** — the row that breaks |
| **MLS** | Terminates it | **Uses it** — no second group, so `-02j.4`'s trade does not arise |
| **Arrival** | Declared | **Hosted** |
| **Non-bypassability** | Admission-controlled (contingent — [0025](0025-the-agentbridge-mediates-with-slim-alone.md), `-t5u`) | **Cooperative — none by design** |

**Containment is mandatory in the hosted mode, and not because we require it.** SHADI's `agentbridge`
*"refuses to start outside a SHADI sandbox"* (`register --slim-endpoint`), as
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) already recorded. So the
question *"is the sandbox optional?"* has two answers rather than one, and this is the tidiest result
of the pair of ADRs taken today: **optional for the relay** — verified by
[0025](0025-the-agentbridge-mediates-with-slim-alone.md), and 0022's off-by-default stands — and **a
precondition of the hosted mode**, by the third party's constraint rather than by our enforcement
need.

## Consequences

- **The hosted mode's one real win is confidentiality, and it is a large one.** It is the only shape
  on the table that mediates SLIM-borne A2A **without** terminating MLS at the enforcement domain,
  because the plaintext it reads is plaintext the hosting endpoint already holds. If `-02j.4`
  concludes the relay's trade is unacceptable to some operator, this is the answer that does not
  require abandoning the flavor — which is a reason to keep it on the record even while it is
  unbuildable.
- **Its cost is that it is cooperative, and that has to be said next to 0023.** Non-bypassability
  drops from the relay's admission-controlled position to the interceptor SDK's *none by design*: an
  agent that does not run SHADI's `agentbridge`, or runs it without our hook, was never in path.
  [0023](0023-the-agentbridge-is-the-default-flavor.md) made the AgentBridge the default flavor partly
  on the strength of that position, so the two modes must never be presented as interchangeable.
  **The relay is the mode the default-flavor claim refers to.**
- **Coverage becomes per-agent rather than per-domain**, which is a different guarantee and not a
  weaker version of the same one. The relay covers everything steered to a name; the hosted mode
  covers exactly the agents whose bridges carry the hook. A mixed MAS is partially covered, and the
  mediation-coverage KPI would have to be computed per component rather than per domain. Nothing to do
  now — `-j5d` should read this before confirming targets if the mode is ever scheduled.
- **`-8pu` gains a fourth consumer shape, and it is the most demanding one.** The mediation core has
  to run as a library inside a third-party Rust process, which is a stronger transport-neutrality
  requirement than the Envoy filter, the supervisor or the relay impose. It is also an input to
  `-02j.3`: a native-Rust core could be linked directly, where a Go one could not be. This is not a
  reason to decide `-02j.3` now — the relay does not need it decided this way — but it is a second
  argument on the same side as [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md)'s.
- **`P11` is a new dependency edge on an existing counterparty, and it is a feature request rather
  than a question.** Unlike `P9` and `P10`, where everything we need already ships
  ([0025](0025-the-agentbridge-mediates-with-slim-alone.md)), this one asks AGNTCY to publish
  `agentbridge`'s `RequestHandler` / `AgentExecutor` seam out of a binary crate. It is **undated and
  off the critical path by construction**: December does not touch it, and a stalled conversation
  costs a mode rather than a flavor — the same optionality argument
  [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) made for `P10`. It folds into
  the `-8gt` engagement rather than opening a fourth relationship.
- **There is a contribution we would offer rather than request, and it should be named.** Making
  SLIM's `MessageHandler` layer stack extensible would give a mediation layer a first-class home
  inside the session layer of any SLIM app. It is Apache-2.0, it is exactly the right shape, and its
  `missing_acks_for` / `participants_list` already expose the L9 acknowledgement primitives our spec
  requires. That is a candidate upstream PR, not a dependency, and it is deliberately not proposed as
  one here.
- **The name collision [0021] accepted knowingly gets materially worse, and this is the ADR that owes
  the reader a warning.** In the hosted mode *the AgentBridge runs inside `agentbridge`*. 0021's
  convention — *the AgentBridge* for ours, *SHADI's `agentbridge`* for theirs — is now doing real work
  rather than avoiding pedantry, and the mode name **Hosted AgentBridge** is chosen to keep the
  sentence sayable. Whether the qualified name 0021 declined should be revisited is a question for
  whoever schedules `-02j.8`, not one to reopen while the mode is unbuildable.
- **Nothing in December moves.** Three flavors, the AgentBridge leading, the relay mode, point-to-point
  and SLIMRPC, `allow` and `block`, evidence from the audit record. `-02j.8` is dated 2027-01-29
  alongside `-02j.2` and `-02j.7`, on the same *deferred, not dropped* terms
  [0013](0013-allow-block-first-modify-and-inject-deferred.md) set.
