# 0022 — An optional containment layer beside the AgentBridge, with SHADI as its first implementation

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted — 2026-08-31. **Adds an optional component, not a flavor** — the six-flavor set
in [0007](0007-deployment-flavors.md) is unchanged, and so is every "six times" count.
**Leaves [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)'s coverage claim
intact**: the contained leg is still *not mediated*, still yields no `Disposition`, and is still not
counted as enforced. Names the component introduced in
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)'s component set. Sourced from
IoC-BHAG ADR 0002's sandbox idea. Closes `-48o`. · **Optionality confirmed with evidence, and two
limits refined**, 2026-09-02 by [0025](0025-the-agentbridge-mediates-with-slim-alone.md) — the
premise this ADR rests on was verified against SLIM's shipped source: a first-class SLIM application
does mediate with SLIM alone, so **off by default is correct rather than merely conservative** and
nothing in the mediation path needs `shadi_sandbox`. Two of the limits below are refined without being
reversed: SHADI now ships a Windows backend (AppContainer plus ACL allow-lists and Job Objects), so
*"Windows has no unprivileged kernel equivalent"* is over-broad — but its network control is
all-or-nothing rather than a port-pinned exit gate, so the **conclusion** that Windows containment is
bypassable holds; and SHADI's *"network filtering on macOS remains all-or-nothing"* is not a
contradiction of the Seatbelt row below, because `remote tcp` accepts only `localhost` or `*`, which
is exactly enough to pin the gate. 0025 also records one thing this ADR did not claim: containment
narrows the *ungoverned SLIM node* reach as well as the HTTPS leg — an argument to **recommend** the
layer, not to require it, and the off-by-default decision is untouched · **Made a precondition in one
mode** 2026-09-02 by [0026](0026-the-agentbridge-has-two-mediation-modes.md) — the containment layer
stays optional for the **relay** mode, and is **mandatory for the Hosted AgentBridge** mode, because
SHADI's own `agentbridge` refuses to start outside a SHADI sandbox. That is the third party's
constraint rather than an enforcement requirement of ours, and it applies to a mode that is not in
December. · **The "Rust enters the component set" consequence resolves in the direction it
anticipated**, 2026-09-07, by [0027](0027-the-agentbridge-runs-natively-in-rust.md) and
[0028](0028-rust-is-the-data-plane-language.md) — the whole data path is **Rust**, so
`shadi_sandbox` can be hosted **in-process** rather than reached out-of-process through `shadictl`.
This ADR is not reopened: the layer stays **optional and off by default** for the relay mode
([0025](0025-the-agentbridge-mediates-with-slim-alone.md)), it still **contains rather than
mediates**, and `-02j.7`'s scope and 2027-01-29 date are unchanged. Body unedited.

**Language placement amendment — 2026-09-10:** [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
supersedes the native-Rust AgentBridge placement in the historical analysis below. The containment
layer remains optional and is not made in-process by this decision.

> **Delivery-scope amendment — 2026-11-03:** Accepted [ADR 0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) postpones SHADi, including this optional
> containment layer. OpenShell's own sandbox is not this layer and adds no mediation coverage.

## Context

[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) drew a boundary around the
SLIM flavor: the AgentBridge mediates A2A and MCP carried by SLIM and nothing else, because it
mediates by *being an endpoint of the sessions it terminates* and an agent's HTTPS call to a model
provider has no session to terminate. That decision was correct and is not reopened here. It rejected
composition with an HTTP flavor for a specific reason — the TLS-interception and HTTP `CONNECT` design
that [`../specs/traffic-paths.md`](../specs/traffic-paths.md) gates behind `-4fo` does not exist, so
mediating that leg was never reachable.

But 0019 settled only the *claim*. It left the leg **uncontained** as well as unmediated. A SLIM MAS
under the AgentBridge today has an egress path that reaches any host on the internet, with no record
and no constraint, and 0019 itself names this as the thing an audience asks about immediately after
seeing cognition-level enforcement on agent-to-agent traffic. The charter compounds it by listing
*bypass prevention* as out of scope (*"a workload that can route around the proxy is not
enforced"*) — true as a statement about mediation, and unsatisfying as the whole answer.

There is a mechanism that addresses containment without touching mediation, and it is already built.
**AGNTCY SHADI** (`github.com/agntcy/shadi`, Apache-2.0, Rust) is a secure runtime for AI agents whose
`shadi_sandbox` crate does exactly this:

- The kernel sandbox — **Landlock** `NetPort::new(port, ConnectTcp)` on Linux ≥ 5.19, **Seatbelt**
  `(remote tcp "localhost:<port>")` on macOS — confines the child's outbound TCP to **one loopback
  port**. A direct `connect()` to anything else is refused by the kernel even if the process ignores
  every proxy environment variable.
- That port is a **userspace SOCKS5 exit gate**, the only way out. Because the child speaks SOCKS5
  with `ATYP=0x03`, the hostname arrives **before DNS resolution**, so the allow-list is checked on
  **DNS names rather than IPs**.
- The allow-list is patchable at runtime — `PolicyPatch { add_net_allow, remove_net_allow }` over a
  control socket, updating a shared `NetAllowlist` in place, with the next connection seeing the new
  policy and no child restart.

SHADI is also where IoC-BHAG ADR 0002's sandbox idea comes from, and it is the same counterparty this
project already depends on for SLIM: **AGNTCY**, `P9`, the engagement `-8gt` says has not been opened.

## Decision

**Add an optional *containment layer* to the component set: a kernel-enforced egress allow-list plus a
single userspace exit gate, hosted beside the AgentBridge.** It is **off by default**, and the
AgentBridge flavor is complete and shippable without it.

**AGNTCY SHADI's `shadi_sandbox` is its first implementation**, named in the record rather than
described generically, and reached **behind a seam** — the containment layer is the component, SHADI
is what fills it. What we take is the **sandbox and the exit gate**. We do **not** take SHADI's
secrets layer, its encrypted memory layer, `agent_secrets`, `trusted_secret_delivery`, or
`inject_secret`.

**The containment layer contains; it does not mediate.** This is the load-bearing distinction, and the
reason 0019 survives:

| | Mediation (the AgentBridge) | Containment (this layer) |
|---|---|---|
| What it sees | The item, in full | A destination name and a port |
| Decides by | A CF `Disposition` over `ioc.cf.enforcement.v1` | A static allow-list, patchable at runtime |
| TLS | Terminates MLS to see payload | **Never terminates TLS** |
| Produces | An audit record and a `TraceItem` | No per-item record |
| Granularity | Per L9 interaction or tool call | Per TCP connection |

So [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)'s coverage table is
**unchanged**. *Agent → external LLM over HTTPS* stays **"Not covered. No mediation, no
`Disposition`, no audit record."* It is not counted as enforced in the demo narrative, in the
mediation-coverage KPI, or in the architecture summary. What changes is one thing only: where the
containment layer is deployed, that leg is no longer **unconstrained** — it can reach the model
providers an operator allow-listed and nothing else.

**The limits are stated, not buried.** From SHADI's own documentation:

- **UDP is not filtered.** Landlock `ConnectTcp` and Seatbelt `remote tcp` do not cover it.
- **Windows has no unprivileged kernel equivalent** (WFP needs admin), so there the gate rests on
  proxy environment variables and is bypassable. Containment is a Linux and macOS property.
- **macOS Seatbelt profiles compile at `exec`**, so filesystem and network patches stage as
  `PendingRestart` rather than applying live; only the command axes apply instantly.
- The exit-gate port is compiled into the kernel rule at spawn, so a restarted gate must rebind the
  same port.

## Consequences

- **The most-asked-about leg of a SLIM MAS gets an answer that is not "nothing".** 0019 made the gap
  visible, which was the right first move and an uncomfortable place to stop. The pairing to state in
  the demo narrative is now precise: the AgentBridge **mediates** what SLIM carries, the containment
  layer **contains** what leaves over HTTPS, and no one claims the second is the first.
- **The charter's out-of-scope line on bypass prevention needs a sentence, not a reversal.** *"A
  workload that can route around the proxy is not enforced"* stays true — the kernel sandbox does not
  make an unmediated call mediated. What it does is bound the blast radius of one. Containment and
  bypass prevention are adjacent and not the same, and the charter should say which of the two this
  is.
- **`-4fo` gains its first concrete mechanism, and stays open.** That discussion — a `severity:high`
  risk parked at P3, carrying the retired non-bypassability issue — has had no candidate mechanism
  attached to it. It now has one, on two of three platforms, for TCP only. This does not resolve it:
  the TLS/`CONNECT` design 0019 gates behind `-4fo` is still absent, and this ADR does not supply it.
- **`P9` grows without gaining a counterparty.** SHADI is AGNTCY, so this adds dependency *surface* to
  an existing relationship rather than opening a second external one — and the engagement `-8gt`
  already calls the likeliest cause of a December slip now covers two AGNTCY components instead of
  one. That cuts both ways: one conversation serves both, and one stalled conversation blocks both.
  The optionality is the mitigation. Because the layer is off by default, a stalled SHADI
  conversation costs an option, not the flavor.
- **`-06w.1` should consider a session-scoped record.** The evidence model is one audit record per
  mediated item, and containment produces no items. If this layer ships, the honest evidence is a
  **session-scoped attestation** — which policy was in force, on which platform, with which
  allow-list — recorded once rather than per call, and given `TraceItem` parity like every other
  field.
- **Rust enters the component set for a second reason.** `wasm/` is already Rust, and `-02j.3` (which
  runtime hosts the mediator) weighs Go-via-UniFFI against native Rust against Python. SHADI is Rust
  and its sandbox is a library, not a service, so a native-Rust AgentBridge could host the
  containment layer in-process while a Go one would reach it through `shadictl`. That is an input to
  `-02j.3`, not a decision here.
- **This is deliberately not on the critical path.** The layer is optional, its bead is new, and
  nothing in the December bar for the AgentBridge
  ([0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md): point-to-point and SLIMRPC,
  `allow`/`block`, MLS terminated per `-02j.4`) depends on it. A December that ships the AgentBridge
  without containment has met its bar.
