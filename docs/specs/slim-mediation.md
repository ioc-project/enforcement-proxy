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

## The optional containment layer

Off by default, and nothing in this spec depends on it
([decision 0022](../decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). Where an
operator deploys it, the agent runs inside a kernel sandbox whose only permitted outbound TCP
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

These are inputs to `ioc-scaling-enforcement-proxy-2my.1`, not decisions taken here.

## Open

- **Which runtime hosts the mediator** — Go through the UniFFI-generated bindings, native Rust, or
  Python alongside the existing A2A and MCP transports. Recorded as a discussion bead.
- **The confidentiality trade** — governed traffic is end-to-end encrypted between each agent and
  the enforcement domain rather than between agents. Pending security review; see
  [decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md).
- **Whether the SLIM controller should express admission policy driven by a CE**, rather than only
  by static operator configuration.
