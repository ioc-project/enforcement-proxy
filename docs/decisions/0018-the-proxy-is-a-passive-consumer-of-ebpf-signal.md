# 0018 — The proxy is a passive consumer of eBPF signal, and the eBPF trace path leaves December

**Status:** Accepted — 2026-08-28. **Amends
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)** — the three December flavors
stand unchanged; the **eBPF black-box trace path leaves the December 2026 prototype**, so the second
half of 0016's title no longer holds. Settles the loader-versus-consumer question
[`../architecture.md`](../architecture.md) had posed without a bead. Closes `-15c.2`; re-targets
`-15c.1` and `-9xf.1`.

**Direction completed** 2026-08-31 by
[0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) — this ADR took the **eBPF
half** of the trace path out of December and left the Envoy filter plus Wasm injector carrying
black-box correlation. 0024 removes that remainder too: the **whole tracing workstream leaves
December**, the contract spec included, so the comparison table below should be read as a step rather
than an end state. The passive-consumer decision itself is unchanged and still stands.

> Packaging clarification — 2026-10-28: PR #347 adds a scoped one-shot namespace loader
> for the [NOA MCP ingress guard](../../backend/bpf/mcp_ingress/README.md). The broad
> no-loader wording below records the historical tracing decision; this newer packet-isolation
> feature requests BPF/NET_ADMIN only during initialization and supplies neither CF decisions
> nor trace propagation. Host tracing loaders, propagator DaemonSets and the deferred passive
> correlation work are not reintroduced. Current boundaries are in [architecture](../architecture.md).

## Context

Two things were true at once and could not both stay true.

**One.** [`../architecture.md`](../architecture.md) described eBPF as optional twice over — the proxy
*"may deploy its **own** eBPF probes — a privileged DaemonSet or similar"*, and/or *"may
opportunistically consume eBPF-derived signal that already exists on the host or cluster."* It named
the choice between the two as an open discussion item, and said it was pending in Beads. It was not:
no bead existed until `-15c.2` was filed on 2026-08-14 during the 0016 consistency audit.

**Two.** [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) had, ten days
earlier, named the eBPF black-box trace path a **December deliverable** and given it a scope in
`-15c.1`: *"host-level eBPF **propagation** of W3C `traceparent` across workloads under the
sidecar-injected Kubernetes flavor."*

Propagation is not consumption. Writing `traceparent` into traffic that does not carry it requires a
program loaded into the kernel, which requires `CAP_BPF` or a privileged deployment, which is the
loader posture. So 0016 had implicitly answered `-15c.2` — in favour of shipping a loader — as a side
effect of dating a deliverable, without the privilege question being argued anywhere. The collision
surfaced on 2026-08-28 when `-15c.2` was taken up on its own terms.

Three considerations decided it. A privileged component is the single hardest thing to get approved
into a deployment, and the December prototype's job is to be *deployed* by peer T3s rather than to
be maximal. The invariant the charter and `architecture.md` both state — *"eBPF is never a
precondition for mediation to start or continue"* — means the loader buys correlation depth, never
enforcement power. And on the December flavor, the Envoy Go HTTP filter plus the Wasm `traceparent`
injector already carry black-box propagation on their own; `architecture.md` says so explicitly, and
calls eBPF's marginal contribution there *"additive — deeper process discovery, filling gaps the
HTTP-level filter alone might miss."*

## Decision

**The proxy does not ship a privileged eBPF loader. It is a strictly passive consumer of
eBPF-derived signal produced by tooling it does not own** — Cilium's data plane, a host agent, or
whatever the cluster already runs. The proxy asks for no `CAP_BPF`, ships no privileged DaemonSet,
and carries no kernel-version support matrix.

**Consequently, the eBPF black-box trace path leaves the December 2026 prototype.** There is no
passive way to deliver `-15c.1` as scoped, because its deliverable is propagation. Rather than
rescope it into a deliverable contingent on cluster tooling we neither ship nor require, it is taken
out of December:

| | 0016 (2026-08-14) | This ADR (2026-08-28) |
|---|---|---|
| December flavors | Sidecar + Envoy, container supervisor, SLIM | **Unchanged** |
| eBPF | Black-box `traceparent` propagation into CF ingestion, under the sidecar-injected flavor (`-15c.1`, `-9xf.1`) | **Not in December.** No loader; passive consumption only, undated |
| December black-box correlation | Envoy filter + Wasm injector, plus eBPF | **Envoy filter + Wasm injector alone** |
| December white-box correlation | OTel SDK (`-3dz.1`) | **Unchanged** |
| Privilege asked of an adopter | Host/kernel privilege for the optional add-on | **None beyond a normal sidecar injection** |

**eBPF remains architecture of record and remains additive.** It is not dropped from the project —
`-15c` keeps its black-box half, and passive consumption of existing eBPF signal stays a supported
enrichment. What is dropped is the December date and the loader. The charter's rule is untouched and
now has nothing arguing against it: *eBPF is additive, never a required or alternative mediation
mechanism.*

## Consequences

- **This reverses the second half of a two-week-old ADR, and the record says so.** 0016's headline
  was *"December carries three flavors **and the eBPF trace path**."* The flavor count survives; the
  eBPF clause does not. 0016 is amended by pointer rather than rewritten, per the 0002 precedent, so
  the reversal is visible rather than quietly edited away — the mirror of how 0016 itself treated the
  2026-07-30 sequencing.
- **M3 (`-9xf.1`) loses the deliverable it was built around.** Its title — *"Black-box trace
  propagation into CF ingestion (carries the December eBPF trace path)"* — no longer describes it.
  M3 still exists and still matters: black-box propagation into CF ingestion via the **Envoy filter
  and Wasm injector** is the December deliverable, and it was always the path actually carrying the
  requirement. `-15c.1` is re-targeted to passive consumption and loses its 2026-10-16 date.
- **December's black-box correlation now rests on one mechanism, not two.** If the Envoy + Wasm path
  has a gap — an agent framework the HTTP filter does not capture well — there is no eBPF add-on
  behind it in December. That gap is now a demo risk rather than a covered case, and should be
  found early rather than at the integration date.
- **The privilege story simplifies to nothing.** The sidecar flavor's constraint table loses its
  "Optional eBPF add-on — privilege" row, and no December flavor asks an adopter for host or kernel
  privilege. The container supervisor's added capability
  ([0017](0017-the-container-supervisor-mediates-transparently-only.md)) is the only elevated ask
  anywhere in the December set, and it is scoped to the agent's own container.
- **`-gxf` is unaffected, and its shape is now clearer.** Whether Cilium mediates or only observes
  keeps its January horizon and its dependency on the M7 spike. Nothing here settles it — but note
  that Cilium running its own eBPF data plane and the proxy consuming what it produces is *exactly*
  the passive posture this ADR adopts, so a Cilium-observes outcome composes with it cleanly.
- **`deployments/`'s host eBPF propagator DaemonSet is not a December artifact.** It is listed among
  the Helm charts in `deployments/README.md`; the packaging epic (`-vpf`) should not carry it into
  the December package, and the chart should not be built against a loader we have decided not to
  ship.
- **Reopening this is a decision, not a discovery.** If a December gap or an adopter requirement
  makes a loader necessary, that is a new ADR that pays the privilege cost deliberately — the same
  discipline `-15c.1`'s own scope note applied to mediation through eBPF: *"if this work starts to
  look like an interception position, stop and re-open."*
