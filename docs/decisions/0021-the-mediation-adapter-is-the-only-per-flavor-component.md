# 0021 — The mediation adapter is the only per-flavor component, and the SLIM one is the AgentBridge

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-08-31. **Names the per-deployment component the six flavors in
[0007](0007-deployment-flavors.md) have always had but never named**, and renames the SLIM one.
**Retires the name "SLIM mediation endpoint" in place** in
[0010](0010-slim-mediation-endpoint-flavor.md) — that ADR keeps its filename, its title and its
mediation argument; only the component's name changes. Does **not** change the six-flavor set in
0007, and does **not** touch any coverage boundary — [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)
stands as written. Gives `-8pu` its statement. Closes `-k1t`. · **A third arrival mode added**
2026-09-02 by [0026](0026-the-agentbridge-has-two-mediation-modes.md) — the AgentBridge gains a second
**mediation mode**, the *Hosted AgentBridge*, whose arrival is neither **transparent** nor
**declared** but **hosted**: nothing is redirected and no name resolves to the mediator, because it
runs in-process inside AGNTCY's `agentbridge`. **The adapter count below stays three**, the
six-flavor set is unchanged, and the addressability test below still separates the three adapters
correctly — the new mode is a fourth *arrival* value, not a fourth adapter. Point **5**'s knowingly
accepted name collision becomes materially worse, and 0026 says so: in the hosted mode the AgentBridge
runs *inside* `agentbridge`. Point 5's separation table is also where 0026 does its analysis — two of
its rows collapse in that mode. · **The three adapters gain a host** 2026-09-07 by
[0027](0027-the-agentbridge-runs-natively-in-rust.md) and
[0028](0028-rust-is-the-data-plane-language.md) — the mediation core and all **three** named adapters
are **Rust**. **The adapter count stays three** and the component structure below is unchanged; what
changes is that the *"where it lives in the tree"* consequence below is no longer gated on `-02j.3`,
and is corrected in place. One remainder tests this ADR's structure at its hardest point: the
**Envoy filter adapter** needs a Rust host and none is established, carried as its own bead rather
than inside `-8pu`. **This language placement is superseded by
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) (2026-09-10): the shared
core and named adapters use Go. The preceding text remains the historical Rust decision.**

> **Implementation clarification — 2026-09-17:** One core is the accepted ownership rule, not proof all adapters exist. Go is selected by 0030. Runtime evidence and the historical flavor/adapter distinction are maintained in the current architecture.

## Context

[0007](0007-deployment-flavors.md) enumerates six deployment flavors and gives each a *mediation
mechanism*. It never names the component that implements that mechanism. The only place the
repository names it at all is [`../architecture.md`](../architecture.md)'s repository map, which calls
`backend/` *"Go enforcement core: sidecar proxy, **filter adapter**, control plane"* — a term that
describes the Envoy instance and silently excludes the other five.

That gap matters more now than it did when 0007 was written, because the flavors have turned out to
differ far less than the six-row table suggests. Everything from buffering an item, through the
blocking submit and the returned `Disposition`, to the audit record and the emitted trace, is one
implementation. What actually varies per flavor is exactly two things: **how traffic arrives**, and
**how `block` is expressed in the local transport**. A local 403 in Envoy, a refused listener in the
supervisor, bus-native non-delivery on SLIM.

`-8pu` has recorded since 2026-07-30 the risk that the Cilium, Envoy, supervisor and SLIM data paths
duplicate mediation logic, and [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)
raised it: the abstraction must now be right **by SLIM**, inside the same milestone, because SLIM is
the first adapter that cannot be implemented as an Envoy filter. The risk has never had a structural
statement, only a warning.

The second gap is the SLIM component's name. "SLIM mediation endpoint" describes what it is
architecturally — 0010's argument is precisely that mediation there means *being* an endpoint — but
it is not a component name in the portfolio's vocabulary. **IoC-BHAG ADR 0002** (2026-08-24, itself
marked Proposed) named the **Agent Bridge** as an enforcement point and identified our SLIM mediation
endpoint as its SLIM leg. Adopting that name aligns this T3 with the BHAG's vocabulary; the question
this ADR has to settle is how far the name extends.

**The extent question is answered by addressing, not by mechanism.** All three adapters terminate a
connection and open an onward one, so mechanism does not discriminate between them. The test that
does is whether the mediator is **addressable as itself within the protocol it mediates**:

| Adapter | Arrival | Does the agent name the mediator? | A bridge? |
|---|---|---|---|
| **Envoy filter adapter** | Transparent | **No.** The agent addresses the real peer and is redirected in. This is the property the charter states as mediation from a deployment change alone (`-9xf.2`) | No |
| **Supervisor adapter** | Transparent | **No.** Since [0017](0017-the-container-supervisor-mediates-transparently-only.md) it redirects inside the container's own network namespace; the request still names the real peer | No |
| **AgentBridge** | Declared | **Yes.** The destination name resolves to the bridge, which holds a second session onward. It has an identity in SLIM's own namespace | **Yes** |

The middle row is worth a note, because it moved. When the proposal behind this ADR was written
(2026-08-26) the supervisor still had a delegated env-var mode, which made the answer *"partly"* and
the test a three-way distinction. [0017](0017-the-container-supervisor-mediates-transparently-only.md)
shipped it transparent-only two days later, so the distinction is now cleanly two-way and the
AgentBridge is the **only** declared participant of the three — a stronger result than the proposal
claimed.

## Decision

**1. "Mediation adapter" is the shared term for the per-deployment component**, generalizing the
repository map's "filter adapter". Its instances are the **Envoy filter adapter**, the **supervisor
adapter**, and the **AgentBridge**; the Cilium adapter and the interceptor SDK are the two remaining
slots, deferred by [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md).

**2. The mediation adapter is the only per-flavor component.** Everything else is shared by every
deployment: the mediation core (buffer → submit → apply → record → emit), the Enforcement client, the
evidence writer, the tracing emitter and trace-context handling — the last two conditional on the
operating model per [0008](0008-white-box-and-black-box-operating-models.md), never on the flavor —
plus the control plane and the BFF and explorer UI off the data path. A count of flavors is a count of
adapters together with their deployment stories, **not** a count of architectures.

**3. The SLIM mediation adapter is the AgentBridge.** "SLIM mediation endpoint" is retired as a
component name and kept in the record: [0010](0010-slim-mediation-endpoint-flavor.md) keeps its
filename, its title and its argument, and [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md)
keeps its path.

**4. The name is not extended to the other two adapters.** Extending it would give the set a single
label, but it would also imply that the agent must address the mediator on Kubernetes — and the
black-box adoption property depends on exactly the opposite being true. "Container supervisor"
likewise stays as the flavor name; it describes PID-1 process supervision accurately.

**5. The collision with AGNTCY SHADI's `agentbridge` is accepted knowingly, not overlooked.** SHADI
ships `crates/agentbridge` and `crates/agentbridge_cli` as a released binary (Homebrew
`agntcy/shadi/agentbridge`, WinGet `AGNTCY.agentbridge`). The two components are cleanly separable:

| | SHADI's `agentbridge` | Ours |
|---|---|---|
| Position | Beside one agent | Between two agents |
| Cardinality | Per agent | Per enforcement domain |
| Role | Publishes an agent **onto** SLIM as an A2A service; context handoff and coordination | Sits **in** the path; submits each item and applies a `Disposition` |
| Relationship to policy | **Subject** — `register --slim-endpoint` refuses to start outside a SHADI sandbox | **Applies** it |
| MLS | Uses it | Terminates it ([0010](0010-slim-mediation-endpoint-flavor.md), `-02j.4`) |

Both names remain in use. Where a document could be read either way it says *the AgentBridge* for
ours and *SHADI's `agentbridge`* for theirs, and [`../glossary.md`](../glossary.md) carries the
distinction as a definition rather than as a footnote.

## Consequences

- **`-8pu` gets a structural answer instead of a warning, and the risk is bounded by construction.**
  If the adapter is the only per-flavor component then there is exactly one place duplication can
  occur, and it is small by construction: arrival and the local form of `block`. That does not make
  the abstraction free — [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)'s
  requirement that it be transport-neutral **by SLIM** rather than by the supervisor is unchanged and
  still the harder claim. What changes is that the risk now has a shape someone can review a design
  against.
- **The name is adopted from a Proposed ADR, and that is a real dependency.** IoC-BHAG ADR 0002 is
  itself marked Proposed. If it changes, this ADR's rename changes with it, and the retire-in-place
  treatment of [0010](0010-slim-mediation-endpoint-flavor.md) is what makes that reversible at the
  cost of a status pointer rather than a re-edit. Confirming the name with the BHAG and SHADI owners
  is outstanding.
- **The collision has an operational cost we are choosing to pay.** In an AgentBridge deployment that
  also runs the optional containment layer ([0022](0022-an-optional-containment-layer-beside-the-agentbridge.md)),
  an operator runs `agentbridge register …` — SHADI's, per agent — beside a component also called
  AgentBridge that is mediating it. The functional distinction is clean; the label is not. The
  alternative, a qualified name such as "Enforcement AgentBridge", was considered and declined in
  favour of portfolio alignment.
- **Flavor count is separate from implementation count** (factual correction, 2026-09-17). The
  containment layer in [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) is an
  option within the AgentBridge flavor, not a seventh flavor. Six target flavors do not imply six
  implementations of the contract: adapters share the mediation core under this decision and 0030.
- **The repository map changes shape.** `backend/`'s "filter adapter" becomes the mediation adapters,
  and the AgentBridge is the first one that is not a filter, not a sidecar, and not on HTTP. Where it
  lives in the tree is an implementation question, gated on `-02j.3` (which runtime hosts the
  mediator) — which this ADR does **not** settle.
  *(The 2026-09-07 Rust placement recorded here was superseded by
  [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md). The tree question now
  has a Go answer; the existing Go Envoy binding remains the supported adapter.)*
- **The AgentBridge's SLIM application name is not decided here.**
  [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md) registers the proxy as
  `<org>/<namespace>/ioc-enforcement-proxy`. That is the name a peer resolves to, so it is now the
  AgentBridge's identity in SLIM's namespace; whether it should be renamed to match is left to
  implementation, and the spec is unchanged until then.
- **No boundary moves.** This ADR renames a component and names a structure. It does not change what
  is mediated, what is claimed, or what any flavor covers.
  [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) in particular is unaffected:
  the AgentBridge mediates A2A and MCP over SLIM and nothing else.
