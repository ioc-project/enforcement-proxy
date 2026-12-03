# 0032 — The reference demo is a purpose-built SLIM MAS mediated by the AgentBridge relay

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted — 2026-09-15. Gives
[0023](0023-the-agentbridge-is-the-default-flavor.md)'s re-pointed demo scenario a concrete shape,
and follows [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) on evidence —
the audit record, and nothing else. Applies the coverage constraints in
[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md),
[0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) and
[0025](0025-the-agentbridge-mediates-with-slim-alone.md) **to the narrative**, where they have so far
only constrained the build. Depends on
[0031](0031-slim-addressing-travels-as-registered-extra-keys.md) for the addressing the submit
carries. Answers the **scenario** third of `ioc-scaling-enforcement-proxy-are` and deliberately
leaves its **venue** and **design-partner** thirds open. The scenario itself lives in
[`../demos/scenario_oct_20.md`](../demos/scenario_oct_20.md).

**Implementation is not scheduled by this decision.** It records what the demo is, so that the
question is settled before someone builds it, and so the December scenario `-02j.9` and `-58t` inherit
a shape rather than re-open one.

> **Amended 2026-09-17 by [0034](0034-demo-profiles-and-permitted-claims.md).**
> Its named integration profile permits a deterministic CE behind real CF. The original blanket
> mock-CE prohibition and mandatory containment beat below are historical. The semantic profile
> still requires a CE that evaluates the actual item/context. See the scenario for current evidence.

> **Amended 2026-10-08 by [0040](0040-mas-lab-is-the-validation-venue.md).**
> The venue and design-partner thirds left open below are answered: MAS-Lab is the venue, this
> scenario carries the charter KPIs, and NOA is the internal design-partner use case, cited in the
> narrative but not measured. The "`-are` is one third answered" consequence below is historical.

## Context

[0023](0023-the-agentbridge-is-the-default-flavor.md) re-pointed M8's primary scenario to *"a SLIM MAS
mediated by the AgentBridge"* on 2026-08-31. Nothing implements that. `-58t.1` still describes a
transport-agnostic scenario (*"book a trip, or SRE triage"*), `-58t.2` builds a **standalone HTTP
reverse proxy**, and `-58t.7` still carries a Kubernetes title its own acceptance criteria contradict.
The re-point lives in acceptance criteria and the roadmap, and nowhere in the demo epic's children.

Meanwhile `-are` records the consequence: *"the charter's KPIs are all measured 'in the reference
MAS', and there is no agreed reference MAS; without one, December's prototype has no venue."* It has
been open since 2026-07-28 at P3.

Four questions have to be answered together, because the answers constrain each other: **which MAS**
is mediated, **where the `Disposition` comes from**, **what role SHADI plays**, and **what the
storyline is**. Three candidate multi-agent systems were weighed:

| Candidate | What it buys | What it costs |
|---|---|---|
| **Purpose-built, two Go agents** on `slim-a2a-go` | Same language as the adapter ([0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)), guaranteed wire compatibility with the relay, deterministic, no LLM key | Weakest *"we did not write it"* claim |
| **CoffeeAGNTCY Corto**, AGNTCY's own two-agent reference MAS | Strongest black-box claim — a MAS we did not write, unmodified | Uses `agntcy-app-sdk`'s SLIM transport, which is **not confirmed to be the SLIMRPC binding** the relay speaks; Python, LangGraph, needs an LLM API key |
| **SHADI `agentbridge` coding agents** | Uses A2A, SLIM, SHADI and our AgentBridge in one shot | `agentbridge` hardcodes `SlimRpcTransport` in a **private Rust crate**, and its `did:key` proof binding (`agntcy/shadi` PR #215) binds a sender to its DID, which a relayed identity may not satisfy |

A toolchain spike on 2026-09-15 established that the purpose-built option is buildable today: the
public modules resolve (`slim-bindings-go/v2 v2.1.2`, `slim-a2a-go v0.3.0`, `a2a-go/v2 v2.1.0`), and a
program exercising **both** halves of a relay — a SLIMRPC `Handler` on the terminated side and a
client `Transport` onward — compiles and links on darwin/arm64. Recorded on `-02j.1`. This confirms
[0025](0025-the-agentbridge-mediates-with-slim-alone.md): the bar needs no AGNTCY code.

## Decision

**The reference demo mediates a purpose-built two-agent SLIM MAS, and the AgentBridge relay is the
thing under demonstration.** Five parts, each of which was a live alternative:

1. **The MAS is purpose-built** — two small Go agents on `slim-a2a-go`, speaking A2A over SLIMRPC,
   point-to-point. The relay terminates a session on each side and republishes.
2. **The `Disposition` comes from a real CF with a real Cognition Engine.** A process-level mock is a
   **development fixture only** and must never appear in a demonstration. This is not a stylistic
   preference: [0012](0012-the-proxy-only-applies-it-never-decides-locally.md) says the proxy never
   decides locally, and a demo whose decision comes from a stub is a demo of the proxy talking to
   itself.
3. **SHADI appears as the containment contrast, not as the MAS.** One agent runs inside a
   `shadi_sandbox`, and the demo shows a contained egress producing **no submitted item, no
   `Disposition`, and no audit record** — beside a mediated call that produces all three. 0022 states
   that difference; this shows it.
4. **The evidence is the audit record alone**, read through the existing read-only BFF. No trace, no
   correlation trail, per 0024.
5. **The demo narrates its own coverage boundary**, in the narrative rather than a footnote, per 0023.
   The obligations are enumerated in the scenario document and are part of the deliverable, not
   presenter discretion.

**Storyline: SRE triage → remediation.** A triage agent delegates to a remediation agent. *"Restart
the checkout deployment in staging"* is allowed; *"scale the production database to zero"* is blocked.
It needs no LLM, and the blocked action is legible to any audience without domain knowledge.

### Rejected

- **CoffeeAGNTCY Corto.** The black-box claim is worth real money and this is the option that would
  buy it. It is rejected on a **factual uncertainty, not a preference**: whether `agntcy-app-sdk`'s
  SLIM transport is the SLIMRPC binding the relay speaks is unverified, and the demo cannot rest on
  it. **Reconsider once that is checked** — the storyline above was deliberately kept
  transport-neutral so Corto could be substituted without rewriting the narrative.
- **SHADI `agentbridge` coding agents.** The most compelling story, on the least verified mechanism:
  a private Rust crate and a DID proof binding that may reject a relayed sender. It is the natural
  demo for the **Hosted AgentBridge** mode ([0026](0026-the-agentbridge-has-two-mediation-modes.md)),
  which is after December.
- **A stub CF on the day.** See part 2.
- **Showing containment as though it were enforcement.** Explicitly forbidden by 0022 and 0023, and
  named here because it is the easiest and most tempting error in this particular demo: the sandbox
  *looks* like it stopped something.

## Consequences

**`-are` is one third answered.** The scenario is chosen and recorded. Its **venue** (Mycelium vs
MAS-Lab), its **design-partner tie**, and the **measurable definition of each charter KPI inside the
scenario** are untouched, and they are the larger part of that bead's acceptance criteria. `-are`
stays open, and pointing at this ADR is not a substitute for finishing it.

**The demo's credibility now rests on CF and a CE being ready**, which is a dependency on another
team rather than on the relay. Part 2 makes that load-bearing on purpose: the alternative is a demo
that proves less than it appears to. Whoever schedules the demo owns a go/no-go on it, and the honest
fallback is to move the date rather than to swap in a stub.

**The purpose-built MAS is a known weakness, stated rather than hidden.** A MAS we wrote cannot
demonstrate that an *arbitrary* MAS needs no application change. What the demo can honestly claim is
narrower: that mediation is transparent to agents that were not written for it, given that the two
demo agents are ordinary `slim-a2a-go` applications with no knowledge of the proxy. The wider claim
waits for Corto or a partner MAS.

**Three claims stay contingent and must not be upgraded by a successful demo.** Non-bypassability
(`-t5u`, the subscription ACL that could not be found shipped), the MLS-termination confidentiality
trade (`-02j.4`), and the steering form — the demo repoints the caller's destination, which is the
verified form, and **not** the controller-routes-a-governed-name form the charter's *"deployment
change, no application change"* claim rests on. A demo that works proves the mechanism, not the
rating.

**No count changes.** Six flavors, five adapter slots, three adapters, two outbound contracts. This
decision picks a scenario; it places no component.
