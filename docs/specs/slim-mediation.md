# Spec — SLIM Mediation (the AgentBridge)

How the proxy mediates agent traffic carried over **SLIM** (Secure Low-Latency Interactive
Messaging). [`traffic-paths.md`](traffic-paths.md) owns the HTTP paths; this spec owns the SLIM ones.

The loop is unchanged — mediate, submit, receive a `Disposition`, apply, record and emit
([`enforcement-rules.md`](enforcement-rules.md)). What changes is that the proxy is a **SLIM
endpoint that relays** rather than an interceptor that observes, because MLS makes the payload
opaque at every network position and a group member cannot withhold a peer's message from the other
members. See [decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md).

## What is mediated

The same two interaction classes, carried differently:

| Class | SLIM carrier | Notes |
|---|---|---|
| **L9 conversations** | Group channels, and A2A over SLIMRPC | The L9 episode is the unit of governance. L9 assumes exactly what SLIM provides: reliable group delivery with per-participant acknowledgement, causal ordering, dynamic groups, and transport-level actor identity. |
| **Tool calling** | MCP over SLIM; A2A over SLIMRPC | `slim-mcp-python` and `slim-a2a-python` are the reference transports. |

A SLIM session whose payload is neither L9 nor a recognized tool-call protocol is mediated at
**metadata level only** — source, destination, channel, size, timing. It is recorded and traced, and
it may be blocked, but `modify` and `inject` do not apply to a payload the proxy cannot interpret,
and the proxy must say so rather than silently downgrade the disposition.

## Naming and registration

The proxy registers as a first-class SLIM application under a hierarchical name of the usual
`organization / namespace / application` shape — for example
`<org>/<namespace>/ioc-enforcement-proxy`. It authenticates like any other SLIM app; SPIRE-based
workload identity is the production expectation and a shared secret is the development path.

Its name is the address governed traffic is steered to. That steering, not packet capture, is what
puts the proxy in path.

## Topologies

Both topologies are specified here and both are the target. **They are not the same milestone.**
[Decision 0016](../decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) puts the
SLIM flavor in the December 2026 prototype narrowed to **point-to-point and SLIMRPC** (`-02j.1`);
**group channels and moderator-based admission control are deferred past December** (`-02j.2`) —
deferred, not dropped, on the terms
[decision 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md) set. The practical
consequence is that the December prototype does not enforce **L9 group episodes** over SLIM, and the
demo should not be written as though it does.

### Point-to-point and SLIMRPC — A2A, MCP *(December bar)*

The caller's destination name resolves to the proxy rather than to the real peer. The proxy holds a
second session onward to that peer, and relays between the two, running the loop on every item.

This mirrors AGNTCY's own `slim-mcp-proxy`, which terminates SLIM and bridges to SSE; the difference
is only that both of our sides are SLIM and there is a disposition in the middle. Because SLIMRPC
carries a response, all four dispositions have a natural form here.

### Group channels — L9 episodes *(deferred past December)*

A hub, not a bus:

- Each participating agent holds a session with the **proxy**.
- The proxy is the member that publishes into the **governed channel**.
- The proxy **moderates** that channel, so the channel manager admits no agent to it directly.

A proxy that merely joined the shared channel could observe every message and stop none of them.
Splitting the channel is what converts membership into control.

## Mediation modes

Everything above describes the **relay** mode. Since
[decision 0026](../decisions/0026-the-agentbridge-has-two-mediation-modes.md) there are two, and the
whole of this spec except this section is written about the first:

| | **Relay** *(the December bar)* | **Hosted AgentBridge** *(after December)* |
|---|---|---|
| Where the adapter stands | An endpoint of two sessions, relaying between them | **In-process inside AGNTCY's `agentbridge`**, at the `RequestHandler` / `AgentExecutor` seam |
| How it reads the payload | Terminates MLS on each side | Reads plaintext the hosting endpoint **already holds**, above MLS |
| MLS | Terminated — traffic is end-to-end encrypted between each agent and the enforcement domain (`-02j.4`) | **Not terminated.** No second group, so that trade does not arise |
| Arrival | **Declared** — the peer's name resolves to the bridge | **Hosted** — nothing is redirected and no name resolves to us |
| Coverage | Per enforcement domain: whatever is steered to the governed name | **Per agent**: only agents whose bridge carries the hook |
| Non-bypassability | Admission-controlled, and contingent — see below | **None, by design** — cooperative, like the interceptor SDK |
| Containment layer | **Optional**, off by default | **Mandatory** — SHADI's `agentbridge` refuses to start outside a SHADI sandbox |

**The relay is the mode every claim in this project refers to** unless a sentence says otherwise —
including the *default flavor* claim in
[decision 0023](../decisions/0023-the-agentbridge-is-the-default-flavor.md), which rests on a
non-bypassability position the hosted mode does not hold. The two modes are not interchangeable and
must not be presented as though they were.

**The hosted mode is not buildable today**, and the reason is worth recording here rather than only in
the ADR: `AgentBridgeRequestHandler` is a private struct in a binary crate
(`crates/agentbridge_cli`), there is no interceptor or middleware chain in `agentbridge`, and SLIM's
own `MessageHandler` layer stack has no registration API. Gated on `P11` and tracked as `-02j.8`,
dated 2027-01-29.

Note what it is **not**: this is not the data-plane hook
[decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md) rejected. That hook sits in a
routing node, **below** MLS, where the payload is ciphertext and only metadata enforcement is
reachable. This one sits inside a session endpoint, **above** MLS, where the plaintext already is.

## Admission control and non-bypassability

Enforcement holds because the SLIM control plane refuses the alternative, not because a network
device caught the traffic:

- The **channel manager** invites participants; only the moderator can, and the moderator is us.
- The **controller** owns route and subscription tables, so a name that should be reachable only
  through the proxy can be made so.

Both are operator-run, which makes this a stronger position than the HTTP flavors hold — there,
bypass is an open question (`ioc-scaling-enforcement-proxy-4fo`). The boundary still has to be
stated: an agent that reaches a **different** SLIM instance, or a channel the operator did not
govern, is unenforced and produces no record.

**This section is a target, not an established property, and the distinction is normative here.**
[Decision 0025](../decisions/0025-the-agentbridge-mediates-with-slim-alone.md) could not confirm the
mechanism the second bullet needs. `agntcy/slim` issue #1554 states the current state as the opposite
of what is assumed above — *"any service connected to a SLIM node can subscribe to any name without
restriction… a misconfigured or malicious service could register subscriptions for names it should
not own, potentially intercepting or disrupting traffic"* — and the controller-pushed subscription
policy that would fix it (#1550/#1554) is closed as `completed` but could not be located in the
source. Until AGNTCY confirms where it shipped (`-t5u`, a named question on the `-8gt` engagement):

- **Mediation is unaffected.** Reading and applying a `Disposition` needs only endpoint membership,
  which [decision 0025](../decisions/0025-the-agentbridge-mediates-with-slim-alone.md) verified.
- **The strength of the claim is affected.** Do not write *"non-bypassable"* about this flavor without
  the contingency, and do not count admission control as an established control in a KPI or a demo
  narrative.
- **Read the symmetry rather than only the risk.** Unrestricted subscription is *how the proxy is
  steered into path at all* — see **Naming and registration** above — and simultaneously how
  something else could be. A fix that lands as a strict ACL is good for the guarantee and is
  something our own registration must then be granted.

Where the **containment layer** below is deployed it narrows one case in this section that mediation
cannot: an agent confined to the exit gate can only reach allow-listed hosts, so it cannot reach an
**ungoverned SLIM node** either. That is an argument for deploying the layer, not a change to any
coverage claim — the traffic is still unmediated and still produces no record. Marked as inference in
[decision 0025](../decisions/0025-the-agentbridge-mediates-with-slim-alone.md); it follows from the
mechanism rather than from a tested configuration.

## The optional containment layer

Off by default, and nothing in this spec depends on it
([decision 0022](../decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)) — a
statement now backed by evidence rather than by argument alone, since
[decision 0025](../decisions/0025-the-agentbridge-mediates-with-slim-alone.md) verified that the
**relay** mode mediates with SLIM alone. **It is a precondition of the Hosted AgentBridge mode**,
however, by SHADI's own constraint rather than ours — see **Mediation modes** above.

Where an operator deploys it, the agent runs inside a kernel sandbox whose only permitted outbound TCP
destination is a loopback **SOCKS5 exit gate**:

- **Kernel channel** — Landlock `NetPort(port, ConnectTcp)` on Linux ≥ 5.19, Seatbelt
  `(remote tcp "localhost:<port>")` on macOS. A direct `connect()` anywhere else is refused by the
  kernel even if the process ignores every proxy environment variable.
- **The gate** — because the child speaks SOCKS5 with `ATYP=0x03`, the hostname arrives **before DNS
  resolution**, so the allow-list is evaluated on **DNS names, not IPs**. It is patchable at runtime
  (`add_net_allow` / `remove_net_allow`) with no child restart.
- **First implementation** — AGNTCY SHADI's `shadi_sandbox`. Same counterparty as SLIM itself (`P9`).

**It contains; it does not mediate, and the distinction is normative here.** The gate never terminates
TLS, so a contained call produces **no submitted item, no `Disposition`, and no audit record**. It must
never be represented as mediated: not in the request log, not in a `TraceItem`, and not in the
mediation-coverage KPI. What it changes is reach, not enforcement — the non-SLIM egress that
[decision 0019](../decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) places
outside this flavor's boundary becomes *constrained* instead of open.

Its limits are part of the specification: **TCP only** (UDP is unfiltered), **Linux and macOS only**
(Windows has no unprivileged kernel equivalent, so the gate is bypassable there), and on macOS the
Seatbelt profile compiles at `exec`, so network policy changes stage as pending-restart rather than
applying live.

Two of those limits are refined by
[decision 0025](../decisions/0025-the-agentbridge-mediates-with-slim-alone.md) without being reversed,
and both refinements exist to stop a reviewer tripping on SHADI's own documentation:

- **Windows.** SHADI now ships a Windows backend — AppContainer plus ACL-based allow-lists and Job
  Objects — so "no unprivileged kernel equivalent" is over-broad. Its network control is
  **all-or-nothing** rather than a port-pinned exit gate, so the conclusion stands: **containment is a
  Linux and macOS property**, and on Windows the gate rests on proxy environment variables and is
  bypassable.
- **macOS.** SHADI's docs say *"network filtering on macOS remains all-or-nothing because Seatbelt
  does not support domain-level or port-level allowlists."* That reads like a contradiction of the
  Seatbelt bullet above and is not: `remote tcp` accepts only `localhost` or `*`, which is exactly
  enough to pin the exit gate and nothing more. Both statements are true — the allow-list is
  evaluated in the **gate**, not in the kernel.

If this layer ships, the honest evidence for it is a **session-scoped attestation** — which policy was
in force, on which platform, with which allow-list — recorded once per sandboxed session rather than
per call, with `TraceItem` parity like every other field
(`ioc-scaling-enforcement-proxy-06w.1`).

## Dispositions on SLIM

`allow` and `modify` are direct. `block` needs a definition, because
[`enforcement-rules.md`](enforcement-rules.md) gives it as an Envoy local `403` and no such thing
exists here.

| Disposition | Form on SLIM |
|---|---|
| **allow** | Republish the item unchanged into the governed session. |
| **block** — SLIMRPC | A structured denial in the RPC response, carrying the reason. The direct `403` analogue. |
| **block** — publish | Do not republish, **and** send a fabric-origin denial control message to the sender. |
| **block** — L9 exchange | Prefer the protocol-native form: a `commit` with `subkind: abort`. Per L9, an episode that does not commit is void, so aborting is how an L9 participant is told the episode will not proceed. |
| **modify** | Republish the amended payload into the governed session. |
| **inject** | Publish the additional messages into the session, marked fabric-origin (below). |

**A blocked item must produce an explicit denial.** Silent non-delivery is not an acceptable
implementation of `block`: it is indistinguishable from a network fault, and it violates L9's
requirement that a sender be told which participants did not acknowledge. This is a correctness
requirement, not a quality-of-implementation note.

### Attribution of injected messages

[`request-log.md`](request-log.md) requires every injected message to be distinguishable from
something an agent said. L9 already carries the field for it: set `actor.id` to the fabric identity
and `actor.attestation` to the signing party, and attach the message causally through
`message.parents`. On a non-L9 payload, the injected message must carry an equivalent
fabric-origin marker or the `inject` cannot be applied.

### Buffering and latency

A SLIM message is already a discrete unit, so "buffer the whole item before submitting it" costs
nothing here — there is no body to stream. The live-path budget on SLIM is the **CF** round trip alone,
which is the smaller half of the HTTP path's cost (`ioc-scaling-enforcement-proxy-bpj`).

## Correlation

W3C `traceparent` rides in **SLIM message metadata** rather than HTTP headers; the obligations of
[decision 0003](../decisions/0003-traceparent-propagation-in-scope.md) — preserve, create at
ingress, forward, write to the record — are otherwise unchanged.

For group L9 traffic the **`message.episode` URN is the better correlation key**, because an episode
spans several messages and several participants. Carry both: the trace ID ties hops together across
transports, the episode URN ties an L9 episode together within one. Both belong on the `TraceItem`
emitted over [`tracing-contract.md`](tracing-contract.md) and in the
[request log](request-log.md).

## What the submitted item must carry

Consequences for [`enforcement-contract.md`](enforcement-contract.md), since `ioc.cf.enforcement.v1` is now implemented
six times:

- A **transport discriminator**, so a CE can tell an HTTP-borne item from a SLIM-borne one.
- **SLIM addressing** — the source and destination name triples, the session identity, and the
  channel name for group traffic.
- The **L9 episode URN**, where the payload is L9.

**Settled 2026-09-15 by [decision 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md).**
All four travel as **registered keys in the published contract's `extra` map** — `ioc.transport`,
`ioc.item.kind`, the `ioc.slim.*` triple keys, and `ioc.l9.episode_urn` — rather than as typed
fields, because CF has already published `v1` and adding a field to it is a compatibility
question rather than a drafting one. The registry that governs them, and the rule that a CE
**MUST ignore** an unrecognised key, live in
[`enforcement-contract.md`](enforcement-contract.md). First-class fields remain the target as a
change request. This closes `ioc-scaling-enforcement-proxy-02j.5` and removes one of
`ioc-scaling-enforcement-proxy-2my.1`'s blockers rather than feeding it.

## Open

- ~~**Which runtime hosts the mediator**~~ — **settled 2026-09-10: Go**, using the SLIM bindings
  ([decision 0030](../decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md),
  closing `-02j.3`). The Go bindings
  (`agntcy/slim-bindings-go`) expose everything this spec needs, so the choice is an accepted cost,
  not a capability gap: cgo, a ~150 MB per-platform static library, async-as-blocking calls, and
  manual `Destroy()` discipline. Rust terminate-and-relay precedents remain references, not the
  selected host.
- **The confidentiality trade** — governed traffic is end-to-end encrypted between each agent and
  the enforcement domain rather than between agents. Pending security review; see
  [decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md). Two inputs arrived on
  2026-09-02 with [decision 0025](../decisions/0025-the-agentbridge-mediates-with-slim-alone.md):
  AGNTCY's own Channel Manager is plaintext-capable by default on every MLS channel it moderates, and
  MLS is **optional per session**, so a MAS may already be running without it. Neither settles
  `-02j.4`; both narrow it.
- **Whether the SLIM controller should express admission policy driven by a CE**, rather than only
  by static operator configuration. Note the prior question this now sits behind: whether the
  controller expresses subscription policy **at all** in the shipped implementation (`-t5u`).
- **Which of the two steering forms a deployment uses** — the controller routing a governed name to
  the AgentBridge, with the caller's configuration untouched, or the caller's destination value
  repointed at the bridge's name. The first is the zero-caller-config story the charter's *deployment
  change, no application change* claim rests on; the second is verified to work but touches per-caller
  configuration. A named question on the `-8gt` engagement.
- **Whether AGNTCY will publish the `agentbridge` mediation seam** the **Hosted AgentBridge** mode
  needs (`P11`, `-02j.8`), and separately whether making SLIM's own `MessageHandler` layer stack
  extensible is worth offering as an upstream contribution
  ([decision 0026](../decisions/0026-the-agentbridge-has-two-mediation-modes.md)).
