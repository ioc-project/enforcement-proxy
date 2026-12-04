# 0015 — CF orchestrates the Cognition Engine chain, not the proxy

> Update 2026-10-28: Rafael withdrew the proposed Enforcement `GetInfo` RPC as
> unnecessary (`4t7` closed). References below retain the historical proposal;
> it is no longer a pending CF agreement. See the [current contract](../specs/enforcement-contract.md).

**Status:** Accepted — 2026-08-13. **Supersedes**
[0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md) on chain orchestration and on the CE
fail-mode; 0004's process-boundary and polyglot rationale stands.
**Confirmed by CF 2026-08-24** — the caveat below is discharged, and this ADR stands as Accepted
outright. See *The caveat, and CF's answer*.
· **Consequences carried through** 2026-08-14: the latency-framing bullet below named only
`slim-mediation.md`, but the single-CE framing it corrects also sat in the charter (design constraint
and the latency KPI), [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md) step 3,
[`../specs/enforcement-contract.md`](../specs/enforcement-contract.md), and beads `-2my.6` / `-bpj`.
All are now CF-aggregate. The decision is unchanged.

## Context

Two current statements contradict each other.

[0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md) says orchestration is ours:

> Chain orchestration, admin, and filter handling stay **proxy-side**.

and a layer of the repo was built on that reading — a proxy-side **Cognition Engine chain and engine
registry** ([`../../backend/internal/README.md`](../../backend/internal/README.md)), Kubernetes
**controllers for the CE service/chain** in the same file, **CRDs for the Cognition Engine chain/service**
in [`../../deployments/README.md`](../../deployments/README.md), a public **CE author API** and a
`cegrpc` adapter "for out-of-process CEs the proxy dials"
([`../../backend/pkg/README.md`](../../backend/pkg/README.md)).

[0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) says orchestration is CF's:

> CF resolves content from what it has already ingested, attaches trajectory context server-side, **and
> calls the Cognition Engines**.

Both cannot hold. 0004 predates 0011 by six weeks, and — decisively — it predates the **reference-only
submit** entirely. 0004 assumed the proxy hands a CE an item to judge. Since 0011 the proxy sends
identifiers and *no content at all*: CF resolves the content and attaches trajectory context. A
proxy-side chain therefore has nothing to orchestrate — it would be fanning out a reference the proxy
cannot itself resolve, to engines that need CF's context to act on it.

The same reasoning disposes of 0004's fail-mode claim (*"a CE failure is a gRPC error the proxy's
fail-mode logic resolves"*). The proxy holds no CE connection, so the error it sees is a **CF** error —
which is exactly what [0012](0012-the-proxy-only-applies-it-never-decides-locally.md)'s degraded-path
rules already assume when they enumerate "CF is unreachable" and "CF cannot resolve the reference".

## Decision

**The proxy holds no CE connection, no CE registry, and no CE chain.** It calls one CF endpoint —
`GetDisposition` on `ioc.cf.enforcement.v1` ([0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md))
— and applies one `Disposition`.

**CE selection, fan-out, ordering, and aggregation are CF-side.** Where multiple Cognition Engines bear
on one item, resolving them into a single `Disposition` is CF's problem, not the proxy's. The proxy has no
say in which CEs are consulted and no view of how their answers combine.

Retired with this: the proxy-side CE chain, the engine registry, the CE service/chain CRDs, the public
CE-author API, and the `cegrpc` "CEs the proxy dials" adapter. A CE author generates against **CF's**
contract; nothing in this repo is their extension point.

What 0004 keeps: a **CE is still a standalone out-of-process gRPC service**, still polyglot, still
independently released. That was never the disputed part — only who dials it.

## The caveat, and CF's answer

*Recorded as written on 2026-08-13, and kept because it is the record of what this ADR was inferred
from:* this resolves the contradiction in favour of 0011 because 0011 is newer, more specific, and was
agreed with the CF team lead — but **CF has not confirmed that it owns chain orchestration.** The
inference is strong (a reference-only submit leaves the proxy nothing to orchestrate with) and it is
still an inference. It is recorded here rather than left open because every downstream artifact — the
proto, the apply path, the six flavors, the Helm charts — needs one answer to build against, and a
proxy-side chain is the more expensive thing to build speculatively. Tracked as a P1 follow-up
(`-4mm`). **If CF answers differently, this ADR is superseded, not amended** — the proxy-side machinery
would have to come back, and the reasoning above should be re-read rather than patched.

**CF answered yes on 2026-08-24, and the caveat is discharged** (`-4mm` closed). In CF's words: the
**Cognition Fabric Node (CFN) owns the orchestration of Cognition Engines** — when a request from the
MAS arrives at CFN and the workflow entails invoking one or more Cognition Engines **in a specific
order (sequencing)**, that workflow is handled by CFN. That is the *Decision* section above, including
the ordering half of it, which was the part the proxy-side chain existed to do. The superseding branch
is closed: the retirements stand, and nothing comes back.

Two things CF's answer did **not** settle, both already carried as separate open work rather than as
caveats on this ADR:

- the **deciding CE's identity** on the `Disposition` — the first *Consequence* below. CF owning the
  fan-out is what makes CF the only party that can supply it, so the answer sharpens the requirement
  instead of removing it; it lands as a required field on `-2my.1`.
- **`GetInfo`'s aggregate semantics** (`-4t7`). "CFN owns orchestration" implies `GetInfo` describes
  CF's aggregate capability across the CEs behind it, but not what that response actually says.

CF's phrasing also notes that orchestration is **workflow-dependent** — sequencing happens when the
workflow calls for it. Nothing in the proxy turns on that: the proxy sees one `GetDisposition` call and
one `Disposition` whether CF consulted one CE or ordered five. It matters only to the latency framing in
the *Consequences* below, where CF's internal fan-out is a budget we do not control and cannot bound
from our side.

## Consequences

- **`Disposition` must carry the deciding CE's identity, and currently cannot.**
  [0012](0012-the-proxy-only-applies-it-never-decides-locally.md) requires the audit record to answer
  "why did this happen?" with *"either a CE identity and a disposition, or an explicit degradation
  event"*; [`../specs/request-log.md`](../specs/request-log.md) has a **Deciding CE** column and
  the former Explorer UI rendered it (removed for OSS on 2026-11-09). But 0011's agreed response is only
  `{action, modify}` — **no CE identity field**. With a proxy-side chain the proxy could have known who
  answered; without one it cannot. This was a latent gap listed in neither 0011 nor the spec; it is now
  unavoidable and becomes a required field on `-2my.1`.
- **The proxy gets materially smaller.** No registry, no chain configuration, no CE CRDs, no operator
  controllers for CE services. It removes a class of the duplicate-mediation-logic risk in `-8pu`: chain
  orchestration was one more thing that would have had to be implemented and kept consistent six times.
- **Two SDK/guardrail beads predate this and 0012.** `-58t.3` (a stub CE the SDK calls over `Evaluate`)
  and `-j3c.2` ("Inline guardrail client + **local enforcement**", enforcing "in-process") describe
  exactly the topology this ADR retires, and `-j3c.2` also cuts against 0012. Both are re-scoped;
  `-j3c.2` is flagged for a human decision rather than silently rewritten, because a dev/test-only stub
  may be a deliberate exception worth keeping under the interceptor-SDK flavor.
- **`docs/specs/enforcement-contract.md` loses its "chain orchestration remains proxy-side" line**, which
  was the spec-level restatement of 0004's claim and the sharpest single contradiction with 0011.
- **Latency framing shifts.** [`../specs/slim-mediation.md`](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md) budgets the SLIM
  live path as "the CE round trip alone"; it is the **CF** round trip, and CF's internal fan-out to
  however many CEs sits inside a budget we do not control. That makes the CASA-derived timeout in
  `-2my.6` a CF-side aggregate, not a single-CE measurement. *(Carried through 2026-08-14 to the four
  other places that still read as one CE: the charter's latency design constraint and latency KPI,
  [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md) step 3,
  [`../specs/enforcement-contract.md`](../specs/enforcement-contract.md), and beads `-2my.6` and `-bpj`.
  The distinction is load-bearing: max-over-CEs and CF's aggregate are different numbers if CF fans out
  sequentially, and `-2my.6` is what the charter KPI target will be set from.)*
- **Nothing about the proxy's position changes.** Still two outbound contracts, still no fabric read
  path, still applies rather than decides — this ADR removes machinery that implied otherwise.
