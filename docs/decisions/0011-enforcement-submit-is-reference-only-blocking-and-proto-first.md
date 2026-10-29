# 0011 — The Enforcement submit is reference-only, blocking, and proto-first

**Status:** Accepted — 2026-08-12. Agreed with the **CF team lead**. The *shape* is settled; several
fields inside it are explicitly TBD and are listed below rather than invented here. ·
**Naming superseded** 2026-08-13 by
[0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md): the contract is now
`ioc.cf.enforcement.v1`, and `/disposition` — demoted below to "spec vocabulary" — became the **RPC
name** `GetDisposition`. Everything this ADR decided about the submit (reference-only, blocking, proto)
is unchanged.

> **Resolved — 2026-10-29:** 0033 was never accepted and is now recorded as superseded by
> [0036](0036-cfn-enforcement-contract-v1.md); the historical note follows.
>
> **Open reconciliation — 2026-09-17:** [0033](0033-content-availability-and-item-identity-before-enforcement.md)
> proposes how CF obtains the exact item before deciding. It is not accepted and does not supersede
> this decision. Post-apply emission cannot satisfy a decision waiting for the same item.
> Current code preserves trace identity but emits no content to CF ingestion. Envoy's traceparent
> composition in ADR 0030 is distinct from the deferred full tracing pipeline.

## Context

`ioc-scaling-enforcement-proxy-2my.2` asked the load-bearing question about the Enforcement contract
(`ioc.ce.v1`): **what does the proxy actually send when it submits a mediated item?** It offered
three options — (1) a **payload-carrying** submit, where the proxy sends the L9 message body or the
tool name and arguments and the CE can decide from the item alone; (2) a **reference-only** submit,
where the proxy sends identifiers and CF/CE resolve content from what ingestion already holds; (3) a
**hybrid**, negotiated per CE via `GetInfo`.

That question gated `-2my.1` (specify the contract), which in turn gates the Envoy filter skeleton
(`-qmp.1`), the apply path (`-qmp.2`), the SLIM addressing work (`-02j.5`), and the SDK
(`-ifh.1`). It was the roadmap's highest-leverage open item.

Two forces decided it. **Consistency across teams** — the CF, CASA, and enforcement surfaces should
speak one IDL rather than a mix of proto and REST. And **the live conversation path** — the proxy
holds the interaction open while it waits, so the call has to be a single blocking round trip with a
bounded timeout, and the party that determines that bound is the CE with the slowest realistic
verdict, currently **CASA**.

## Decision

**Option 2: the Enforcement submit carries identifiers, not content.** The proxy sends who is
talking to whom, in which workspace and which MAS, under which trace — and nothing of what was said.
CF resolves content from what it has already ingested, attaches trajectory context server-side, and
calls the Cognition Engines.

**The call is proto, not REST**, and **blocking**: the proxy submits and waits for a `Disposition` on
the request path.

### The agreed request

```
{
  "extra":   TBD,          // headers / metadata envelope
  "payload": {
    "workspace_id":         UUID4,
    "mas_id":               UUID4,
    "source_agent_id":      str,
    "destination_agent_id": str,
    "trace_id":             UUID4 | str
  }
}
```

| Field | Type | Status |
|---|---|---|
| `extra` | — | **TBD.** Envelope for headers and metadata; shape not yet agreed. |
| `payload.workspace_id` | UUID4 | Agreed as a field. **Its definition is an IoC-portfolio question, not a CF-invocation one** — it must mean the same thing across T3s, not only when calling CF. |
| `payload.mas_id` | UUID4 | Agreed, same portfolio-level caveat. |
| `payload.source_agent_id` | str | Agreed. |
| `payload.destination_agent_id` | str | Agreed. |
| `payload.trace_id` | UUID4 \| str | Agreed. **The proxy must be able to observe this ID in order to coordinate spans** — how it does so is a sync with Pavan, and it ties the Enforcement contract to the [Tracing contract](../specs/tracing-contract.md) (`-3dz.2`, `-4hf`). |

### The agreed response

```
{
  "action": "allow" | "block",   // "modify" TBD
  "modify": bool                 // optional
}
```

`allow` and `block` are agreed. **`modify` is TBD** — both whether the action exists and what the
optional boolean means alongside it. **`inject` was not enumerated**; see Consequences.

### Timeout

**TBD, and derived from the CASA CE.** The number is not ours to pick: it is whatever the slowest
in-scope CE can answer within, and it becomes the proxy's live-path budget
(`ioc-scaling-enforcement-proxy-bpj`).

## Consequences

- **The ingestion race named in `-2my.2` is now real and must be specified.** A reference-only submit
  on a blocking call means the CE decides on an item it can only see if the content reached CF
  ingestion first. The proxy's trace emit is currently specified as **asynchronous and forbidden from
  gating the apply step** ([`enforcement-rules.md`](../specs/enforcement-rules.md), step 5). Those
  two statements cannot both stand unqualified: either the ordering becomes a requirement on the
  Tracing path for mediated items, or CF must define what a CE returns when the reference does not
  resolve yet. Filed as a follow-up.
- **An unresolvable reference is a decision the proxy would be making.** If CF cannot resolve the
  item in time, the answer the proxy applies is a fail-open or a fail-closed default — which is
  exactly the shape of the disagreement in `ioc-scaling-enforcement-proxy-x3h`. This ADR does not
  settle it; it raises its priority.
- **`trace_id` alone may not identify the item being held open.** One trace spans many messages and
  tool calls; the proxy blocks on *one* of them. Unless CF can join on something item-level — a
  `span_id`, a message identifier, or the L9 `message.episode` URN — the reference identifies a
  conversation rather than the thing awaiting a verdict. This is the sharpest technical gap in the
  agreed request and is filed as a follow-up.
- **`inject` is unaccounted for.** It is first-class in
  [0001](0001-mediation-and-disposition-at-the-mas-boundary.md), in
  [`enforcement-rules.md`](../specs/enforcement-rules.md), in [0010](0010-slim-mediation-endpoint-flavor.md)'s
  rejected alternatives, and in the M4 apply task (`-qmp.2`). The agreed response surface does not
  carry it. This ADR records the response **as agreed** and does **not** retire `inject` — that would
  be an architecture change, and it needs an explicit answer from CF, not an inference from a field
  list.
- **`modify` cannot be applied as specified.** An action plus a boolean carries no replacement and no
  patch, so there is nothing to apply and nothing to record as the applied form — which
  [`enforcement-rules.md`](../specs/enforcement-rules.md) requires and `-9fx` tracks. Note the
  asymmetry a reference-only request creates: content would flow **CF → proxy** on a `modify` while
  never flowing **proxy → CF** on the submit.
- **Content stays off this contract, which helps the trust-boundary questions.** Cross-vendor and
  cross-org enforcement (`-4fo`) gets easier when the enforcement call carries no conversational
  content. The exposure moves to CF ingestion, where it already was.
- **The SLIM confidentiality trade still holds, but its justification shifts.** [0010](0010-slim-mediation-endpoint-flavor.md)
  terminated MLS because payload-blind positions cannot `modify` or `inject`. Enforcement no longer
  needs the proxy to *send* payload — but CF can only resolve a reference if the content reached
  ingestion, and on SLIM the proxy is the only component that can put it there. The trade is now
  carried by the **Tracing** contract rather than the Enforcement one (`-02j.4`).
- **The transport discriminator and SLIM addressing are still missing** (`-02j.5`). The agreed
  payload is HTTP-shaped: two agent IDs and a trace ID. There is no way for a CE to tell an HTTP
  mediation from a SLIM one, no room for SLIM name triples or session identity, and no field for a
  tool call's identity as distinct from an agent-to-agent message.
- **`/disposition` is settled as a naming question, not a second surface.** Proto is preferred, so
  the contract remains gRPC `ioc.ce.v1` returning a `Disposition`; the endpoint-sounding name in
  discussion is spec vocabulary, not an HTTP route. Closes that sub-question in `-2my.2`.
- **Synchronous-vs-asynchronous is closed for `-2my.1`.** It is blocking. What remains open there is
  the timeout value, `modify` semantics, `inject` attribution, and the fail-open default.
- **`workspace_id` and `mas_id` become an IoC-level coordination item.** They must be agreed across
  the portfolio rather than defined by this contract, or the same UUID means different things in two
  T3s. Filed as a follow-up.
- **Nothing about the proxy's position changes.** Still two outbound contracts, still no fabric read
  path, still applies rather than decides.
