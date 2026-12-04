# 0023 — The AgentBridge is the default flavor and December's lead deliverable

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-08-31. **Re-targets the flavor sequencing** set on 2026-07-30 and
re-targeted on 2026-08-14 by
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) — December still carries
**three** flavors and the 2026-12-15 date does not move; what changes is which one leads. **Retires
"sidecar + Envoy is the default flavor"** in [0007](0007-deployment-flavors.md) and
[0005](0005-enforcement-node-of-the-ioc-cognition-fabric.md), in place. Does **not** change the
six-flavor set in 0007, any December bar, or any coverage boundary. Uses the name and the component
set from [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) and the optional layer
from [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md). Closes `-sef`. · **One of
"the project's top two gates" is discharged** 2026-09-07 by
[0027](0027-the-agentbridge-runs-natively-in-rust.md) — `-02j.3` is decided as **native Rust**, so
the consequence below naming `-02j.4` and `-02j.3` as the top two now names one. `-02j.4` (MLS
confidentiality review, 2026-09-25) remains, and this ADR's point that it must land early enough to
still change the build holds. The `-qmp.1` consequence below gets **worse, not better**: M1
bootstraps an **Envoy** skeleton in **Go**, and 0027/[0028](0028-rust-is-the-data-plane-language.md)
supersede the Go work while leaving the Envoy adapter's Rust host unestablished. Re-pointing M1
remains the schedule owner's call, on the terms this ADR set. Body unedited.

**Language placement amendment — 2026-09-10:** [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
supersedes the native-Rust placement recorded above. The AgentBridge and Envoy adapter use Go; this
ADR's flavor sequencing is unchanged.

> **Delivery-scope amendment — 2026-09-17:** Accepted [ADR 0035](0035-proposed-delivery-sequencing.md)
> reduces December delivery to AgentBridge relay and Kubernetes/Envoy via explicit manifests.
> Supervisor and automatic injection are deferred without replacement dates. December 15 stays
> unchanged. Earlier three-flavor/dated-supervisor statements below are historical; remaining
> architecture and behavior decisions are retained.

> **Delivery-scope amendment — 2026-11-03:** Accepted [ADR 0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) delivers the AgentBridge in December
> through OpenShell sandboxes and the OpenShell middleware adapter, for A2A/MCP over HTTP/1.x only.
> SLIM transport enforcement leaves December with SHADi. Lead-flavor statements below are historical.

## Context

[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) says the thing this ADR relies
on: *"which flavors ship first is a delivery question, not an architecture one."* It then pulled SLIM
from January into December on the argument that **SLIM is the transport the T3 most needs to prove** —
L9 names "A2A over SLIM" as its exemplar transport, and a December prototype that mediates only HTTP
demonstrates the enforcement loop on the transport our own peer T3 is least likely to use.

It stopped one step short. Having made that argument, it left **sidecar + Envoy** marked *(default)*
and left the integrated demo, `-58t.7`, specified as *"end-to-end enforcement on a **Kubernetes**
MAS."* So the flavor the project most needs to prove is the third of three, and the demo that proves
the project leads with the flavor whose argument 0016 ranked second.

Two things since have changed what leading with SLIM costs.
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) establishes that the
**mediation adapter is the only per-flavor component**, so building the AgentBridge first means
building the shared core against the hardest adapter first, which is the direction `-8pu` has wanted
all along — 0016 already required the abstraction to be transport-neutral *by* SLIM, and building
SLIM first is the only sequence that makes that requirement structural rather than aspirational.
[0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) adds an optional containment
layer beside it, which gives the SLIM path an answer for the egress leg
[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) declared uncovered.

The word "default" was also carrying two claims at once. 0007 states them in one sentence —
*"Kubernetes is the primary target. The sidecar + Envoy flavor is the default"* — but they are
separable, and flavor selection has never actually been a preference: a MAS on Kubernetes takes the
Envoy adapter, a containerized MAS without Kubernetes takes the supervisor adapter, a MAS on SLIM
takes the AgentBridge. Selection follows from substrate. What "default" really names is which flavor
the project leads with — builds first, demonstrates first, and documents first.

## Decision

**The AgentBridge, with its optional containment layer, is the default flavor and December's lead
deliverable.** It is the first flavor built, the first demonstrated, and the first documented.

**Two claims are separated and both kept:**

- **The AgentBridge is the default flavor** — the lead deliverable, and the first section of
  [`../architecture.md`](../architecture.md)'s flavor walk-through.
- **Kubernetes remains the primary production substrate**, served by the sidecar + Envoy flavor. That
  claim is unchanged, and it is not the same claim as defaulthood.

**Selection still follows from substrate, not preference.** Nothing here tells an operator on
Kubernetes to deploy an AgentBridge.

**December still carries three flavors and the 2026-12-15 date does not move.** Every December bar
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) set is unchanged, including the
AgentBridge's: point-to-point and SLIMRPC only, `allow`/`block`, MLS terminated per `-02j.4`, group
channels deferred to January. This ADR reorders; it does not rescope. Cilium holds 2027-01-29 and the
interceptor SDK remains unscheduled.

**`-58t.7` (M8) re-points.** Its primary scenario becomes a **SLIM MAS mediated by the AgentBridge**,
with the Kubernetes MAS as the second scenario. The narrative obligation from
[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) is unchanged and now more
load-bearing, not less: the demo must name the uncovered legs in the narrative itself, and — with
[0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) — must not let "contained"
be heard as "enforced".

## Consequences

- **`P9` moves from "the riskiest of three flavors" to "gates the lead deliverable", and this is the
  price of the decision.** `-8gt` calls the AGNTCY dependency *"the single most likely cause of a
  December slip"*, and no engagement has been opened. Its own escalation rule — if the engagement is
  not open by `-02j.4`'s date, re-defer SLIM to January — now reads differently: what it would defer
  is the **default** flavor, and the fallback is a December that leads with Envoy after documenting
  that it leads with SLIM. This ADR does not mitigate that. It concentrates it, deliberately, and the
  mitigation remains a relationship someone has to open.
- **`-02j.4` and `-02j.3` become the project's top two gates.** The confidentiality review of
  terminating MLS at the enforcement domain (2026-09-25) and the mediator runtime choice
  (2026-10-09) already gated a December flavor. They now gate the lead one. `-02j.4` in particular is
  a review [0010](0010-slim-mediation-endpoint-flavor.md) justified but never carried out, and it
  needs to land early enough that its answer can still change the build.
- **`-8pu` becomes structural rather than a warning.** 0016 required the shared abstraction to be
  transport-neutral by SLIM; leading with SLIM means the core is written against the non-HTTP adapter
  first and the HTTP adapters reuse it, rather than the reverse. Combined with
  [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md), the risk this ADR most
  reduces is the one 0016 most raised.
- **`-qmp.1` (M1) no longer matches the lead flavor.** It bootstraps the backend Go module **and the
  Envoy L7 filter skeleton**, dated 2026-09-04. Under this ADR the lead adapter is the AgentBridge,
  whose runtime is not chosen until `-02j.3` on 2026-10-09 — so M1 cannot simply be re-pointed at it.
  This is flagged, not resolved: re-pointing M1 is a dated commitment, and it interacts with `-0w8`
  (M1 is already dated a week *before* the contract that blocks it). Both belong to whoever owns the
  schedule.
- **The Envoy flavor loses defaulthood without losing anything else.** It remains the flavor for the
  primary production substrate, its December bar is untouched, and it is still the only flavor whose
  adoption cost is deployment-only with no image change. What it loses is first position in the
  documents.
- **`-vpf` (Deployments) is now packaging in a different order**, and it is one of three P1/P2 epics
  carrying a 2026-12-15 date with no children at all. Leading with the AgentBridge means its first
  artifact is the AgentBridge's deployment and control-plane configuration rather than the sidecar
  Helm chart.
- **The charter's commitment does not grow, and the record is kept.** Unlike
  [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md), which increased what the T3
  promises, this ADR changes an order. But it raises the *risk* concentration against the same date,
  which is the mirror image of the same problem, and whoever owns the KPI targets (`-j5d`) should read
  the `P9` consequence above before confirming them. The superseded sequencing is retired in place in
  [`../charter.md`](../charter.md) and [`../roadmap.md`](../roadmap.md) rather than deleted.
