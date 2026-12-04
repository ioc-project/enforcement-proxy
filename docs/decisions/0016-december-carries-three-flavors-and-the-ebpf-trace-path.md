# 0016 — December carries three flavors and the eBPF trace path

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-08-14. **Re-targets the delivery scope** set on 2026-07-30 in the
[charter](../charter.md), the [roadmap](../roadmap.md) and the
[architecture of record](../architecture.md). · Does **not** change the six-flavor set in
[0007](0007-deployment-flavors.md), and does **not** re-open
[0010](0010-slim-mediation-endpoint-flavor.md) — this ADR moves a date and draws a delivery bar, it
does not move a boundary. Settles `-98p`. · **Amended** 2026-08-28 by
[0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) — the three December flavors below
stand, but **the eBPF black-box trace path leaves December**: the proxy ships no privileged eBPF
loader, so the propagation deliverable this ADR dated (`-15c.1`) has no passive form and is
undated. The second half of this ADR's title no longer holds. · **Supervisor bar completed**
2026-08-28 by [0017](0017-the-container-supervisor-mediates-transparently-only.md) — the
supervisor's December bar below says "through **one** interception mode — whichever `-df5.1`
selects"; that mode is **transparent**, and there is no second mode left to defer. · **Sequencing
re-targeted** 2026-08-31 by [0023](0023-the-agentbridge-is-the-default-flavor.md) — the three December
flavors, their bars and the 2026-12-15 date are all **unchanged**; what changes is which one leads.
The **AgentBridge** (this ADR's "SLIM mediation endpoint", renamed by
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)) becomes the default flavor and
December's lead deliverable, so the *(default)* marker on the sidecar + Envoy row below is a
historical record. 0023 takes this ADR's own premise — *"which flavors ship first is a delivery
question, not an architecture one"* — one step further than it went. · **December scope reduced
again** 2026-08-31 by [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) — the
three flavors, their bars and the date all still stand, but the **whole tracing workstream leaves
December, the contract spec included**, so the prototype carries **one** CF contract rather than two
and its evidence is the audit record alone. Between 0018 and 0024 this ADR's title has lost its second
half entirely. · **One of the three December blockers this ADR created is closed** 2026-09-07 by
[0027](0027-the-agentbridge-runs-natively-in-rust.md) — `-02j.3`, the AgentBridge's runtime, is
decided as **native Rust**. `-02j.4` (the MLS confidentiality review) and `-02j.5` (the transport
discriminator) remain. No date, bar or flavor count moves.

**Language placement amendment — 2026-09-10:** [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
supersedes the native-Rust runtime recorded above. The delivery bar, date, and flavor count are
unchanged.

> **Delivery-scope amendment — 2026-09-17:** Accepted [ADR 0035](0035-proposed-delivery-sequencing.md)
> reduces December delivery to AgentBridge relay and Kubernetes/Envoy via explicit manifests.
> Supervisor and automatic injection are deferred without replacement dates. December 15 stays
> unchanged. Earlier three-flavor/dated-supervisor statements below are historical; remaining
> architecture and behavior decisions are retained.

## Context

[0007](0007-deployment-flavors.md) enumerates six deployment flavors. It does not sequence them, and
it should not — which flavors ship first is a delivery question, not an architecture one. That
sequencing was set on 2026-07-30 and lives in three places: the charter's *"In scope is not the same
as in December"*, `roadmap.md`'s *Delivery Shape*, and a paragraph in `architecture.md`. All
three say the same thing — **December carries two** (sidecar + Envoy, container supervisor), SLIM and
Cilium are 2027-01-29, the interceptor SDK is unscheduled — and `roadmap.md` gives the reason:
*"Sequencing the flavors this way keeps the mid-December date credible."*

Two things have changed since. **SLIM has become the transport the T3 most needs to prove**: L9 names
"A2A over SLIM" as its exemplar transport, and a December prototype that mediates only HTTP
demonstrates the enforcement loop on the transport our own peer T3 is least likely to use. And
**eBPF's December status was never stated** — the charter calls it additive, `architecture.md`
folds it into the sidecar section rather than giving it a heading, and no bead owns it, so whether
the December prototype propagates traces via eBPF at all was left to be discovered rather than
decided.

The alternative to pulling SLIM in was moving the integrated date. That trade was considered and
rejected: 2026-12-15 is the date the two peer T3s that block on us are planning against — CASA
(`P4`) and Detective Active Investigations (`P5`).

## Decision

**The December 2026 prototype carries three flavors — sidecar + Envoy, the container supervisor, and
the SLIM mediation endpoint — plus the eBPF black-box trace path.** Cilium holds **2027-01-29**. The
interceptor SDK remains **unscheduled**.

**The 2026-12-15 date does not move.** It holds because each flavor's December bar is narrowed, not
because three flavors cost what two did. The bar is part of this decision, not an implementation
detail left to whoever picks the work up:

| Flavor | The December bar | Deferred past December |
|---|---|---|
| **Sidecar + Envoy** *(default)* | Unchanged — mediate the in-scope HTTP paths, submit, and apply `allow`/`block` on a live L9 interaction (`-qmp.2`, `-58t.7`) | — |
| **Container supervisor** | `allow`/`block` on a containerized MAS without Kubernetes, through **one** interception mode — whichever `-df5.1` selects *(→ **transparent**, [0017](0017-the-container-supervisor-mediates-transparently-only.md))* | The second interception mode *(→ none: delegated does not ship)* |
| **SLIM mediation endpoint** | **Point-to-point and SLIMRPC only** — A2A and MCP over SLIM (`-02j.1`) — `allow`/`block`, with MLS terminated per `-02j.4` | **Group channels and moderator-based admission control** (`-02j.2`) |
| ~~**eBPF** — *additive, not a flavor*~~ **Withdrawn from December** by [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) | ~~Black-box `traceparent` propagation into CF ingestion under the sidecar-injected Kubernetes flavor (`-9xf.1`)~~ — propagation requires a loaded program, and the proxy ships no eBPF loader. December black-box correlation rests on the **Envoy filter + Wasm injector** alone | **Any mediation through eBPF** — *and now propagation too; passive consumption of existing eBPF signal stays supported and undated* |

**eBPF is named here as a December deliverable, and is still not a flavor.** The charter's rule —
*"eBPF is additive, never a required or alternative mediation mechanism"* — stands unchanged, as does
`architecture.md`'s decision to group the six flavors under five headings. This ADR settles what
eBPF must *do* by December; it deliberately declines to promote it, because promoting it would make
the black-box trace path look like a mediation position it is not.

Both deferrals are **deferred, not dropped**, on the terms
[0013](0013-allow-block-first-modify-and-inject-deferred.md) set: they remain architecture of record,
they are not the target of the first delivery.

## Consequences

- **P9 — the AGNTCY dependency — moves onto the December critical path, and it is the riskiest thing
  in this ADR.** [`../dependencies.md`](../dependencies.md) argued that a 2027-01-29 SLIM date "buys
  engagement lead time but does not create it". December does not buy it either. AGNTCY is the
  project's **only counterparty outside the IoC portfolio** — no sibling T3, no shared roadmap, no
  ability to have a contract changed for our convenience — and **no engagement has been opened**.
  This is the single most likely cause of a December slip, and it is owned as a relationship, not as
  code. Tracked as `-8gt`, dated to the earliest SLIM gate.
- **`-02j.3`, `-02j.4` and `-02j.5` become December blockers rather than January ones.** Which
  runtime hosts the mediator, the security review of terminating MLS at the enforcement domain, and
  the transport discriminator plus SLIM addressing in the Enforcement contract all now gate a
  December deliverable. `-02j.5` is the earliest-dated of the three and also blocks `-2my.1`, so the
  SLIM pull-in reaches the contract critical path, not only the SLIM build. `-02j.4` in particular is a confidentiality trade that
  [0010](0010-slim-mediation-endpoint-flavor.md) justified but did not review; it needs to land early
  enough that the answer can still change the build.
- **The shared mediation abstraction must cross the HTTP/non-HTTP boundary by December.** `-8pu` —
  duplicate mediation logic per flavor — was previously sized against two HTTP flavors that differ
  only in where they stand, with SLIM's different transport arriving in January. It now has to be
  right for a terminating SLIM endpoint inside the same milestone. `architecture.md` said the
  abstraction "has to be right by the supervisor, not by Cilium"; it now has to be right **by SLIM**,
  which is a stronger claim and an earlier date.
- **Cilium is alone in January, and its open disagreement is no longer urgent.** `-gxf` — whether
  Cilium mediates or only observes — keeps its January horizon. Nothing in this ADR settles it.
- **SLIM's group topologies leave the December prototype, so L9 group episodes are not enforced in
  it.** [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md) specifies point-to-point/SLIMRPC
  and group channels together; only the first half is December. The demo (`-58t`) cannot claim
  enforcement of L9 group episodes over SLIM, and should not be written as though it can.
- **The charter's commitment grows, and the record is kept.** This is the mirror of
  [0013](0013-allow-block-first-modify-and-inject-deferred.md): where that ADR reduced what the T3
  promises by December, this one increases it. The superseded 2026-07-30 sequencing is retired in
  place in [`../charter.md`](../charter.md) rather than deleted, so the increase is visible rather
  than quietly edited away, and should be read by whoever owns the KPI targets (`-j5d`).
- **Ownership is recorded, but not here.** The same discussion assigned the flavors and surfaces to
  people. That belongs in [`../team-assignments.md`](../team-assignments.md), which is the record for
  who holds what; an ADR records what was decided about the system, not about the team.
