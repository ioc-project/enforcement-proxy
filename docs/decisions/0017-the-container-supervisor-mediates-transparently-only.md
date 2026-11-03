# 0017 — The container supervisor mediates transparently only

**Status:** Accepted — 2026-08-28. **Settles the question
[0007](0007-deployment-flavors.md) explicitly left open** — *"How the supervisor gets the child's
traffic is not settled by this ADR"* — and fixes the one interception mode
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) left to be chosen in the
supervisor's December bar. Does **not** change the six-flavor set in 0007. Closes `-df5.1`.

> **Implementation clarification — 2026-09-17:** Transparent redirect remains the selected mode, but owning PID 1 and requesting a capability do not prove complete interception or non-bypassability. Block semantics, child privileges, alternate paths and payload visibility remain unimplemented/unverified. See -x8v and the current architecture.

> **Delivery-scope amendment — 2026-09-17:** Accepted [ADR 0035](0035-proposed-delivery-sequencing.md)
> reduces December delivery to AgentBridge relay and Kubernetes/Envoy via explicit manifests.
> Supervisor and automatic injection are deferred without replacement dates. December 15 stays
> unchanged. Earlier three-flavor/dated-supervisor statements below are historical; remaining
> architecture and behavior decisions are retained.

> **Implementation amendment — 2026-11-03:** Accepted [ADR 0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) realizes the non-Kubernetes runtime
> flavor through NVIDIA OpenShell's supervisor and its egress middleware hook instead of a
> proxy-owned Go PID-1 supervisor, which will not be built. The transparent-only principle below is
> retained: OpenShell policy routes sandbox egress through its proxy, and no delegated mode ships.
> The block form becomes OpenShell's platform-owned denial, subject to qualification.

## Context

[0007](0007-deployment-flavors.md) added the container supervisor as the **no-Kubernetes production
path**: a process running as PID 1 inside the agent's container, spawning the original command as its
child and mediating its traffic. It deliberately declined to say *how* the traffic reaches the
supervisor, and named two sub-modes that differ in **strength**, not merely in mechanism:

- **Delegated** — the supervisor sets proxy environment variables for the child process. No added
  container capability, works on any host. A client library that ignores proxy configuration
  bypasses enforcement **entirely and silently**: no error, no record, no signal that mediation was
  skipped.
- **Transparent** — the supervisor redirects the child's traffic inside the container's own network
  namespace. Genuinely non-bypassable by the child, and the only mode that matches the black-box
  operating model ([0008](0008-white-box-and-black-box-operating-models.md)). Requires an added
  capability at container start, which some hosts refuse.

[`../specs/traffic-paths.md`](../specs/traffic-paths.md) opens with the sentence that makes this a
shipping question rather than a tuning one: *"a workload that can bypass the proxy is not
enforced."* Shipping the delegated mode as an unmarked option would make the project's
non-bypassability claim conditional on a client library's behaviour — a condition no operator can
verify and no audit record would reveal, because a bypassed call produces no record at all.

[`../architecture.md`](../architecture.md) had already adopted transparent as the **target default**
without formally deciding it, and left both the formal adoption and the delegated mode's shipping
status open. This ADR closes both.

## Decision

**The container supervisor mediates by transparent in-netns redirect, and that is the only mode it
ships.** The delegated environment-variable mode **does not ship** — not as a default, not as a
fallback, not as a documented option.

The supervisor therefore **requires the added capability at container start**. Where the host refuses
it, the supervisor flavor is **unavailable**, and that is reported as unavailability rather than
degraded to a weaker mode.

The rejected alternative — shipping delegated as a marked, non-enforcing convenience — was
considered and declined. A mode present in the product is a mode that gets used, and "enforced" and
"not enforced" are not two settings of one feature. Nothing in the mediation core prevents a future
ADR from reopening this if a concrete adopter environment demands it; that would be a new decision
with the reach cost paid deliberately.

## Consequences

- **The supervisor's reach shrinks, and it shrinks precisely where the flavor was aimed.**
  [0007](0007-deployment-flavors.md) added this flavor for compose hosts, edge and air-gapped boxes,
  and design-partner evaluation environments — the environments *least* likely to grant an added
  capability. This is the real cost of the decision and it is not hedged: some adopters 0007 named
  will now find the flavor unavailable rather than weakened. What they get instead is an honest
  answer at deployment time rather than a silent enforcement gap at runtime.
- **The December bar for the supervisor is now fully specified.**
  [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) set it as `allow`/`block`
  on a containerized MAS without Kubernetes *"through **one** interception mode — whichever `-df5.1`
  selects"*, with the second mode deferred past December. There is no second mode to defer: the
  deferral row is now empty, and `-df5.2` (supervisor core) builds one path rather than two.
- **The supervisor's non-bypassability claim becomes unconditional.**
  [`../architecture.md`](../architecture.md) calls owning PID 1 *"the strongest non-bypass position
  short of a cluster data plane"* — a claim that was previously true only of the mode we had not
  committed to. It is now true of the flavor as shipped, with no caveat about the child's client
  library.
- **The supervisor's degradation table loses a row and gains a precondition.** "Running in delegated
  mode" is no longer a degradation mode because it is no longer reachable. "Host refuses the added
  capability" moves from a caveat on the target default to a hard precondition on the flavor.
- **`-4fo` (bypass prevention needs explicit design) narrows on this flavor.** The general question
  stays open across the other flavors, but the supervisor no longer contributes a known,
  ships-by-default bypass to it.
- **This does not touch the transparent/delegated dimension elsewhere.** Interception mode remains a
  first-class architecture dimension independent of the flavor
  ([`../specs/traffic-paths.md`](../specs/traffic-paths.md)); delegation is still a legitimate way
  for traffic to reach the *sidecar* flavor, where the pod, not a client library, decides the
  routing. What this ADR forbids is the supervisor relying on the child's cooperation to be in the
  path at all.
