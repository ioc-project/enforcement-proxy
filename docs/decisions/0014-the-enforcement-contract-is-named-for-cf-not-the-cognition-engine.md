# 0014 — The Enforcement contract is named for CF, not the Cognition Engine

> Update 2026-10-28: Rafael withdrew the proposed Enforcement `GetInfo` RPC as
> unnecessary (`4t7` closed). References below retain the historical proposal;
> it is no longer a pending CF agreement. See the [current contract](../specs/enforcement-contract.md).

**Status:** Accepted — 2026-08-13. **Supersedes the naming** in
[0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md),
[0005](0005-enforcement-node-of-the-ioc-cognition-fabric.md),
[0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) and
[0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md). The **substance** of all
four is unchanged — this ADR renames a contract, it does not move a boundary.

## Context

The proxy's Enforcement contract was called **`ioc.ce.v1`** — `ce` for Cognition Engine. Every decision
about who the proxy actually calls says **CF**:

- [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md): *"CF resolves content
  from what it has already ingested, attaches trajectory context server-side, **and calls the Cognition
  Engines**."*
- [0012](0012-the-proxy-only-applies-it-never-decides-locally.md): *"Every enforcement outcome traces to
  a `Disposition` returned by the Enforcing **CF API**."*
- [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md): *"**CF becomes the only fabric
  contract counterparty** — one negotiation, two contracts."*
- [0001](0001-mediation-and-disposition-at-the-mas-boundary.md): *"**Submit** the `L9 messages / tool
  calls` item **through the Enforcing CF APIs**."*

So the repo ships a **CE-named contract that is only ever spoken to CF**. The name dates from
[0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md) (2026-07), when the CE was modelled
as the thing the proxy dials. It survived [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)
by explicit choice — *"the contract remains gRPC `ioc.ce.v1` returning a `Disposition`"* — a reasonable
call at the time, because 0011 was settling the submit's *shape* and did not want to widen its scope to
vocabulary.

The cost has since come due. The name is load-bearing in how people read the architecture, and the prose
has drifted to match it rather than to match the decisions: the spec (then `ce-grpc-contract.md`) opened
*"Pointer-spec for how the proxy reaches a Cognition Engine"*, [`../glossary.md`](../glossary.md) called
`ioc.ce.v1` *"the versioned gRPC contract a CE implements"*, and a whole layer of the code-tree READMEs
described a CE the proxy dials directly. Both readings cannot be right, and the contract's own name was
the strongest argument for the wrong one.

There is also an asymmetry with no recorded reason: the Tracing contract got the fabric prefix
(`ioc.cf.tracing.v1`) when [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) named it;
the Enforcement contract, decided earlier, did not.

## Decision

**The Enforcement contract is `ioc.cf.enforcement.v1`.**

| | Was | Is |
|---|---|---|
| Proto package | `ioc.ce.v1` | **`ioc.cf.enforcement.v1`** |
| Service | *unnamed* | **`Enforcement`** |
| Submit RPC | `Evaluate` | **`GetDisposition`** → `Disposition` |
| Capability RPC | `GetInfo` | `GetInfo` — kept, re-scoped below |

- **`ioc.cf.enforcement.v1`**, not `ioc.cf.v1`. It mirrors `ioc.cf.tracing.v1`, so the two contracts are
  one namespace apart rather than one a special case of the other, and it leaves `ioc.cf.*` free for a
  future CF surface instead of spending the whole `v1` namespace on enforcement.
- **A service name, at last.** The repo named *no* service anywhere — only a package and two method
  names. `Enforcement` matches the contract's name in every doc.
- **`GetDisposition`** replaces `Evaluate`. `/disposition` had been circulating as an endpoint name;
  [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) correctly refused it as an
  HTTP route and demoted it to "spec vocabulary". It is promoted here to what it should have been: the
  **RPC name**. The call remains **proto and blocking** — 0011's *proto, not REST* decision is untouched.
- **`GetInfo` is kept but re-scoped, and its semantics are an open question for CF.** It currently means
  "which disposition kinds *a CE* can produce". On a CF-facing contract it has to mean CF's **aggregate**
  enforcement capability across the CEs behind it — which is not the same thing and is not ours to define.
  Filed rather than invented.
- **The proxy has no CE-direct path.** `Evaluate`/`GetInfo` were never the proxy's calls to a Cognition
  Engine; the CF↔CE leg is CF's business and is not a contract this T3 owns. See
  [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md), which retires the last
  machinery that assumed otherwise.

## Rejected alternatives

- **`ioc.cf.v1`** — the name first proposed. Rejected as asymmetric with `ioc.cf.tracing.v1`: it claims
  the entire CF `v1` namespace for one of two contracts, and a third CF surface would then have nowhere
  natural to go.
- **Keep `ioc.ce.v1`** — the status quo 0011 chose. Rejected because the name is the single most
  effective source of the "proxy dials a CE" misreading, and the cost of the rename only grows.
- **`/disposition` as an HTTP route** — would re-open 0011's *proto, not REST* decision, which was
  settled with the CF team lead on consistency grounds.

## Consequences

- **Roughly seventy references across twenty-seven files change.** Living docs are rewritten in place;
  ADR bodies keep `ioc.ce.v1` with a status pointer, so the record of what was decided when survives
  (the [0002](0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) precedent). The spec file
  `ce-grpc-contract.md` is renamed to
  [`enforcement-contract.md`](../specs/enforcement-contract.md), symmetric with `tracing-contract.md`.
- **The rename is free now and expensive later.** No `.proto` and no code exist yet. Once the proto lands
  and six deployment flavors generate against it, a package rename is a breaking change across all six —
  the same argument `-2my.5` makes for reserving enum values.
- **`GetInfo`'s meaning is now an open question** where before it was merely wrong. Tracked as a
  follow-up needing a CF answer, alongside a convention for the `ioc.cf.*` namespace so a third contract
  does not invent a third shape.
- **Nothing about the proxy's position changes.** Still two outbound contracts, still no fabric read
  path, still applies rather than decides. This ADR corrects what the contract is *called*.
