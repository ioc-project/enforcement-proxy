# 0010 — SLIM is mediated by a terminating endpoint, not by network interception

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted — 2026-07-30 · **Delivery scope re-targeted** 2026-08-12 by [0013](0013-allow-block-first-modify-and-inject-deferred.md) — `modify` and `inject` are deferred out of the initial delivery, so the "full `Disposition` surface" argument below is a **target-state** argument. 0013 explicitly says **not** to re-open this ADR on that basis: the trade stands, and [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) moved its justification to the **Tracing** contract · **Naming superseded** 2026-08-13 by [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) — the Enforcement contract is now `ioc.cf.enforcement.v1`; `ioc.ce.v1` is kept below as the historical record · **Delivery scope re-targeted** 2026-08-14 by [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) — this flavor moves from 2027-01-29 into the **December 2026 prototype**, narrowed to point-to-point and SLIMRPC, with the group-channel hub and moderator admission control deferred. The mediation argument below is **untouched** · **Coverage boundary drawn** 2026-08-28 by [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) — the mediation argument below is again untouched; what 0019 settles is what a SLIM deployment may be *claimed* to cover: **agent-to-LLM HTTP(S) is outside this flavor's boundary**, no composed HTTP position is supported alongside it, and complete configured-path coverage for a SLIM MAS is no longer claimed · **Renamed** 2026-08-31 by [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) — the component this ADR calls the *SLIM mediation endpoint* is now the **AgentBridge**, the SLIM instance of the **mediation adapter**. The name is retired **in place**: this file keeps its filename and its title so existing references resolve, and the mediation argument below is untouched again. Read every occurrence of "SLIM mediation endpoint" below as "AgentBridge" · **Promoted to the default flavor** 2026-08-31 by [0023](0023-the-agentbridge-is-the-default-flavor.md) — the AgentBridge is now December's lead deliverable rather than the third of three; the December bar 0016 narrowed is unchanged · **Optional containment layer added beside it** 2026-08-31 by [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) — an off-by-default kernel-enforced egress allow-list that **contains but does not mediate** the non-SLIM egress 0019 declared uncovered. Not a flavor, and it does not widen this ADR's boundary · **Verified against SLIM's shipped source, and corrected in place**, 2026-09-02 by [0025](0025-the-agentbridge-mediates-with-slim-alone.md) — the mediation argument below **holds**: an app may hold many sessions, an endpoint holds its own session's MLS keys, a moderator does read plaintext, and a plain group member cannot veto delivery. Two claims below are corrected where the external documentation this ADR quoted has since been rewritten: **Context point (3)**, whose "serve solely as a channel moderator" quotation no longer resolves to any AGNTCY source and whose non-participation reading the implementation contradicts, and the **non-bypassability** paragraph, which becomes contingent on a subscription ACL that could not be found shipped (`-t5u`). Filename, title and Decision are untouched · **A second mediation mode added beside the relay** 2026-09-02 by [0026](0026-the-agentbridge-has-two-mediation-modes.md) — the terminate-and-relay design below is the **relay mode**, the default and December's bar; a **Hosted AgentBridge** mode that mediates in-process inside AGNTCY's `agentbridge`, above MLS and without terminating it, is a target after December. Not a flavor, and this ADR's rejected fourth alternative — a hook inside the SLIM **data-plane node** — stays rejected, because that hook sits below MLS and the hosted one sits above it · **The runtime is decided** 2026-09-07 by [0027](0027-the-agentbridge-runs-natively-in-rust.md) — the AgentBridge is a **native Rust** SLIM application, and the wider language boundary is drawn by [0028](0028-rust-is-the-data-plane-language.md). The consequence below reading *"the runtime that hosts the mediator is deliberately not decided here"* is **corrected in place**, on this ADR's own 0025 precedent; the three candidates it enumerates are kept as the record of what was weighed. Filename, title and the mediation argument are untouched again. Closes `-02j.3`

**Language placement amendment — 2026-09-10:** [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
supersedes the native-Rust runtime recorded above. The AgentBridge uses Go and the SLIM bindings;
the mediation argument and coverage boundary are unchanged.

**Addressing amendment — 2026-09-15:** [0031](0031-slim-addressing-travels-as-registered-extra-keys.md) settles **how** the transport
discriminator and SLIM addressing called for in this ADR's consequences actually travel: as
registered keys in the published contract's `extra` map, not as typed fields. The mediation
argument, the coverage boundary and the December bar are unchanged.

**Security position amendment — 2026-10-08:** [0039](0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md)
accepts the confidentiality trade in the first consequence below as the December security position,
on an owner self-review with no independent review, and states the guarantees the enforcement domain
must hold. It also records that the justification has moved again: since
[0036](0036-cfn-enforcement-contract-v1.md) the case for plaintext rests on explicit denial,
held-request integrity and authenticated source, not on ingestion or `modify`/`inject`. The
rejection of disabling MLS on governed sessions stands. The mediation argument is unchanged.

> **Historical implementation-count clarification — 2026-09-17:** References below to six
> contract implementations or sixfold rework describe the original risk, not the current design
> or a count of shipped adapters. ADRs 0021/0030 require one shared Go mediation core. The
> published CF API exists; current field gaps and adapter coverage are documented in
> [the enforcement contract](../specs/enforcement-contract.md) and
> [architecture](../architecture.md).

**Current topology clarification — 2026-11-18:** [0041](0041-shadi-sender-verifier-replaces-slim-relay.md)
replaces this historical terminating relay with SHADi sender authorization and direct peer SLIM
transport. [0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) postpones SHADi
and selects AgentBridge A2A/MCP on OpenShell for December. The original trade below is retained
as history; it is not a description of the current transport or release scope.

## Context

Every flavor in [0007](0007-deployment-flavors.md) is HTTP-shaped, and the
[charter](../charter.md) places non-HTTP protocols out of scope *"pending explicit design."* This
ADR is that design, for one protocol.

The reason to do it now is that **the thing we govern is moving off HTTP**. L9 is specified as
transport-agnostic and names **"A2A over SLIM"** as its exemplar transport, alongside a set of
transport requirements: reliable delivery to a group with per-participant acknowledgement, causal
delivery semantics, groups whose membership change mid-episode aborts the episode, and actors
carrying a transport-level identity. None of that is expressible as an HTTP path. AGNTCY ships
production transports for **both** of our interaction classes — `slim-a2a-python` (SLIMRPC for A2A)
and `slim-mcp-python` (MCP over SLIM) — so a MAS assembled from them is invisible to us today.

SLIM (Secure Low-Latency Interactive Messaging) is an AGNTCY / Linux Foundation project: a
data plane that routes on hierarchical names, a session layer providing point-to-point and group
sessions with **MLS (RFC 9420) end-to-end encryption**, and a control plane of a controller (routes,
subscriptions, node registration) and a channel manager (group creation and moderation).

Three properties of SLIM decide the shape of this ADR:

1. **Payloads are opaque in the network.** MLS encrypts at the session layer, independently of
   transport TLS, so — in the IETF draft's words — *"terminating a TLS connection at an intermediate
   routing node does not compromise confidentiality: routing nodes see only metadata and an opaque
   encrypted blob."* A proxy in a network position sees metadata and nothing else.
2. **A group fans out to every participant.** Every member of a SLIM channel receives every publish.
   A proxy that merely joins a governed channel gains visibility but **no** ability to stop a peer's
   message from reaching the other members.
3. **A moderator holds admission control.** The session creator is the moderator and is alone able to
   invite and remove participants. Together with the controller's route and subscription tables, this
   is an operator-held admission-control point. *(**Corrected 2026-09-02** by
   [0025](0025-the-agentbridge-mediates-with-slim-alone.md). This point read **"A moderator need not
   participate"** and cited SLIM as saying a moderator may "serve solely as a channel moderator"
   rather than take part. That phrase no longer resolves to any AGNTCY source — a GitHub-wide search
   returns only this file — and it was almost certainly accurate against pre-v1 docs that have since
   been rewritten. More to the point, the **implementation contradicts the non-participation
   reading**: a moderator subscribes to the data channel and holds the group keys
   (`crates/session/src/session_moderator.rs`). The admission-control claim this point exists to make
   is unaffected — and the group-channel hub in
   [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md) in fact **requires** the moderator to
   read payloads, so the correction strengthens the design rather than weakening it.)*

(1) and (2) together are fatal to the obvious approach. Our dispositions are not allow/block —
`modify` and `inject` are first-class ([0001](0001-mediation-and-disposition-at-the-mas-boundary.md))
— and neither is reachable from a position that cannot read the payload or withhold delivery.

## Decision

**Add a sixth deployment flavor: the SLIM mediation endpoint.** The proxy registers as a
first-class SLIM application under its own hierarchical name and **terminates sessions on both
sides** of every governed interaction, relaying between them. It is a legitimate MLS member of each
session it terminates; it never attempts to read a session it is not in.

This is the **best-fit integration approach for the proxy as it exists today**. The proxy's current
value is not transport visibility alone; it is the ability to apply the full `Disposition` surface
returned by CF — `allow`, `block`, `modify`, and `inject` — and to record the submitted and applied
forms. SLIM's data plane is intentionally a routing layer, while its session layer makes payloads
opaque to network positions. Therefore any integration that only observes packets, joins a channel,
or hooks a router would either lose `modify` / `inject`, turn `block` into silent non-delivery, or
collapse into metadata-only enforcement. Terminating as an endpoint is the one shape that preserves
the proxy's current features while respecting SLIM's security model.

Two topologies, one per SLIM session type:

- **Point-to-point / SLIMRPC** — for A2A and MCP over SLIM. The caller's destination name resolves
  to the proxy, which holds a second session to the real peer. This is structurally the same move
  AGNTCY already makes in `slim-mcp-proxy`, which terminates SLIM and bridges to SSE; ours is
  SLIM-to-SLIM with the mediate → submit → apply loop in between.
- **Group channels** — for L9 episodes. A hub: each agent holds a session with the proxy, and the
  proxy is the member that republishes into the governed fan-out channel. The proxy moderates that
  channel, so the channel manager never admits an agent to it directly.

**Non-bypassability is delegated to SLIM's control plane rather than to packet capture.** An agent
reaches a governed channel only if the channel manager invites it and the controller routes it.
This is a stronger position than the HTTP flavors hold — there, bypass is a network question the
charter leaves open (`ioc-scaling-enforcement-proxy-4fo`); here it is an admission decision by an
operator-run service.

*(**Made contingent 2026-09-02** by [0025](0025-the-agentbridge-mediates-with-slim-alone.md). The
paragraph above needs the control plane to own **who may subscribe to what**, and that could not be
confirmed in SLIM's shipped source. `agntcy/slim` issue #1554 states the opposite of the assumed
state — *"any service connected to a SLIM node can subscribe to any name without restriction… a
misconfigured or malicious service could register subscriptions for names it should not own,
potentially intercepting or disrupting traffic"* — and the controller-pushed subscription policy that
would fix it (#1550/#1554) is closed as `completed` but was not locatable. **Mediation is unaffected;
only the strength of this claim is.** Read the paragraph as a target rather than an established
property until AGNTCY confirms where the ACL shipped, and note the symmetry: the same missing check is
how the proxy is steered into path and how something else could be. Tracked as `-t5u`.)*

The behavioural detail — naming, the disposition mapping onto SLIM and L9, correlation, and
admission control — is specified in [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md).

### Rejected alternatives

- **Mediate SLIM from the transparent flavors** (sidecar+Envoy, eBPF, Cilium). Defeated by MLS: the
  payload is ciphertext at every network position. Would reduce us to metadata-only enforcement and
  silently drop `modify` and `inject`, which
  [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md) forbids — the proxy may not
  quietly narrow a disposition it cannot apply.
- **Join every governed channel as an in-group observer.** Yields the plaintext but not the control:
  a group member cannot prevent a peer's publish from reaching the other members. Observation is the
  Analytics tier, and the Analytics tier does not need us.
- **Require MLS to be disabled on governed sessions.** MLS is optional per session, so this would
  work. It is rejected: buying enforcement by turning off the protocol's confidentiality guarantee
  is a worse trade than the one taken below, and it would make our presence a downgrade attack that
  an operator could not distinguish from an attacker's.
- **An enforcement hook inside the SLIM data-plane node.** Non-bypassable and topology-neutral, but
  MLS still leaves the payload opaque, so it buys only metadata enforcement — who may talk to whom,
  channel admission, rate. Kept on the table as a *complement* for admission control, not as the
  mediation path; it is already largely expressible through the controller.

## Consequences

- **Confidentiality changes shape, and this must be said plainly.** Governed traffic is no longer
  end-to-end encrypted *between agents*; it is end-to-end encrypted **between each agent and the
  enforcement domain**. This is the same trade an organization already accepts when a sidecar
  terminates TLS, but on SLIM it is louder, because end-to-end MLS is one of the protocol's headline
  properties. Anyone deploying this flavor is choosing enforcement over agent-to-agent opacity, and
  the choice should be explicit rather than a side effect. Tracked for security review as a
  discussion bead.
- **This is the first flavor that changes *what* is mediated, not just *where* the proxy sits.** The
  other five differ in mechanism while all speaking HTTP. That makes the **shared mediation
  abstraction non-negotiable** rather than merely advisable: the submit-and-apply core must be
  transport-neutral, because it now has a consumer that is neither an Envoy filter nor a cluster
  data plane and cannot be made into one (`ioc-scaling-enforcement-proxy-8pu`).
- **The Enforcement contract is now implemented six times.** `ioc.ce.v1`'s deliberate
  transport-cleanliness stops being a stylistic preference and becomes load-bearing: the
  submitted-item message needs a **transport discriminator** and room for SLIM addressing — the name
  triple, the session identity, and the L9 episode URN. Hard input to
  `ioc-scaling-enforcement-proxy-2my.1`.
- **`block` needs a bus-native definition.** [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md)
  defined it as an Envoy local `403`, which does not exist here. The mappings are specified in
  [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md); the load-bearing rule is that a blocked
  message must produce an explicit denial, never silent non-delivery — silence is indistinguishable
  from a network fault and would violate L9's requirement that the sender learn which participants
  did not acknowledge.
- **Correlation moves off HTTP headers.** `traceparent` rides in SLIM message metadata, and for a
  group episode the L9 `message.episode` URN is the better correlation key. Amends
  [0003](0003-traceparent-propagation-in-scope.md).
- **A new external dependency.** This is the project's first dependency on a component outside the
  IoC portfolio — the SLIM protocol, its bindings, and the controller and channel-manager APIs. See
  `dependencies.md` row P9.
- ~~**The runtime that hosts the mediator is deliberately not decided here.**~~ **Decided 2026-09-07
  by [0027](0027-the-agentbridge-runs-natively-in-rust.md): native Rust.** *Corrected in place on
  this ADR's own [0025](0025-the-agentbridge-mediates-with-slim-alone.md) precedent, because the
  bullet asserted an open question that is now closed.* The candidates are kept as the record of what
  was weighed — Go through the UniFFI-generated bindings keeps one core but puts an FFI dependency
  inside the Go binary; Rust is native to SLIM but was argued to fork the mediation core; Python is
  fastest and matches where the A2A and MCP transports already live. Two things settled it: the
  *"forks the mediation core"* cost assumed a Go supervisor **no ADR ever decided**
  ([0028](0028-rust-is-the-data-plane-language.md)), and the Go bindings' costs proved operational
  and permanent — cgo, a ~150 MB per-platform static library fetched from GitHub Releases,
  async-as-blocking calls that pin a thread, and manual `Destroy()` discipline. The discussion bead
  `-02j.3` is closed.
- **Latency is better here than on HTTP, not worse.** A SLIM message is already a discrete unit, so
  the buffering that dominates the HTTP path's budget has no streaming penalty. This partially
  answers `ioc-scaling-enforcement-proxy-bpj`.
- **Nothing else about the proxy changes.** Still two outbound contracts, still no fabric read path,
  still applies rather than decides.
