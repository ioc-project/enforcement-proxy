# 0019 — Agent-to-LLM HTTP(S) is outside the SLIM flavor's coverage boundary

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted — 2026-08-28. **Draws a coverage boundary around
[0010](0010-slim-mediation-endpoint-flavor.md)** — its mediation argument is untouched; what changes
is what a SLIM deployment may be *claimed* to cover. Amends the December demo claim set by
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md). Closes `-02j.6`. ·
**Component renamed** 2026-08-31 by
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) — read "SLIM mediation
endpoint" below as **AgentBridge**. · **Containment added beside the boundary, which does not move**
2026-08-31 by [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) — an optional
kernel-enforced egress allow-list **contains** the agent-to-LLM leg without **mediating** it. It
never terminates TLS, so the coverage table below is unchanged: that row stays *"Not covered — no
mediation, no `Disposition`, no audit record"*, and the leg is still not counted as enforced
anywhere. What changes is that where the layer is deployed the leg is no longer *unconstrained*.

## Context

[0010](0010-slim-mediation-endpoint-flavor.md) governs A2A and MCP **carried by SLIM**: MLS makes
every network position payload-blind, so mediation means terminating SLIM sessions on both sides and
relaying. That argument is sound and unchanged.

It does not reach an agent's call to an external model provider. That call is HTTPS to a third-party
endpoint — [`../specs/traffic-paths.md`](../specs/traffic-paths.md) path 2, *agent → external LLM* —
and it never enters a SLIM session at all. The SLIM mediation endpoint cannot see it, because it is
not a network interception position: it mediates by *being an endpoint of the sessions it terminates*,
and there is no session here to terminate.

The architecture presents the six deployment flavors independently and has never defined how their
coverage **composes**. So a SLIM MAS mediated by the SLIM endpoint has, today, an unstated and
unmediated LLM boundary — and M8 (`-58t.7`) could truthfully demonstrate SLIM enforcement while
claiming a coverage it does not have.

Two facts constrain the answer more than they first appear. The first is that
[`../specs/traffic-paths.md`](../specs/traffic-paths.md) already lists **TLS interception and HTTP
`CONNECT`** under *Boundaries / needs design*: *"not covered and require explicit design before they
can be claimed."* An agent-to-LLM call is HTTPS to a host we do not terminate, so mediating it was
never reachable without that design landing first. The second is that the December window is already
carrying an external dependency with no engagement opened (AGNTCY, `P9`, `-8gt`) on the SLIM path
itself.

Four topologies were considered: composing the SLIM endpoint with a sidecar or supervisor for HTTP
egress; giving the SLIM mediator its own HTTP forward-proxy entrypoint over a shared transport-neutral
core; using the interceptor SDK for the LLM leg in cooperative environments; and declaring the leg
outside the boundary. The first three all require the TLS/`CONNECT` design that does not exist, and
each would have to specify routing ownership, `traceparent` continuity across SLIM metadata and HTTP
headers, and how two mediating components produce **one** audit record per item — none of which is
specified today.

## Decision

**Agent-to-LLM HTTP(S) traffic is outside the SLIM flavor's coverage boundary.** The SLIM mediation
endpoint mediates A2A and MCP carried over SLIM, and nothing else. No composed HTTP mediation
position is supported alongside it, and the SLIM mediator gains no HTTP entrypoint.

**The project and M8 stop claiming complete configured-path coverage for a SLIM MAS.** The following
are stated as uncovered and are **not counted as enforced** anywhere — not in the demo narrative, not
in the mediation-coverage KPI, not in the architecture summary:

| Case | Status under the SLIM flavor |
|---|---|
| A2A over SLIM / SLIMRPC | **Mediated** — the December bar (`-02j.1`) |
| MCP over SLIM | **Mediated** — the December bar (`-02j.1`) |
| L9 group episodes over SLIM | **Deferred to January** (`-02j.2`, [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)) |
| Agent → external LLM over HTTPS | **Not covered.** No mediation, no `Disposition`, no audit record |
| Any other non-SLIM egress from a SLIM agent | **Not covered** |

Nothing here restricts an operator from *also* running an HTTP flavor beside a SLIM MAS. What is
withheld is the **claim**: that composition is unspecified and untested, so we do not document it, do
not demonstrate it, and do not count it.

This is a boundary, not a retirement. Covering the LLM leg is exactly the work that
[`../specs/traffic-paths.md`](../specs/traffic-paths.md) already gates behind explicit TLS and
`CONNECT` design (`-4fo`); when that lands, composing it with SLIM becomes a decision that can be
made on evidence rather than on hope.

## Consequences

- **The most-asked-about leg of a SLIM MAS is the uncovered one, and saying so is the point.** An
  audience shown cognition-level enforcement on agent-to-agent traffic will ask about the model call
  next. The answer is now a documented boundary rather than an improvised one, which is the whole
  value of taking this decision before the demo rather than during it.
- **M8's coverage claim must be amended, not footnoted.** `-58t.7` and the demo narrative (`-58t.5`)
  describe end-to-end enforcement on a MAS; for the SLIM scenario they must name the uncovered legs
  in the narrative itself. A demo that shows only the covered path and stays silent about the rest is
  the failure this ADR exists to prevent.
- **The charter's mediation-coverage KPI narrows again.** It already reads *"measured against the
  December bar … which **excludes L9 group episodes over SLIM**."* It now also excludes agent-to-LLM
  traffic wherever the SLIM flavor is the mediating position. Whoever owns the KPI targets (`-j5d`)
  should read this row before confirming them.
- **`-8pu` loses one of its arguments but not its case.** An HTTP entrypoint on the SLIM mediator
  would have been a fifth consumer of the shared mediation core; it is not being built. The core is
  still needed for the Envoy filter, the Cilium data path, the supervisor and the SLIM endpoint, and
  SLIM is still the flavor that proves it carries no HTTP assumption.
- **The container supervisor is not a workaround for this.** Since
  [0017](0017-the-container-supervisor-mediates-transparently-only.md) it ships transparent-only and
  requires an added capability, and it would still face the same undesigned TLS boundary on an HTTPS
  call to a third party. Reaching for it here would trade a documented gap for an undocumented one.
- **This is scoped to the SLIM flavor.** The five in-scope HTTP paths in
  [`../specs/traffic-paths.md`](../specs/traffic-paths.md) — path 2 included — are unchanged for the
  HTTP flavors, subject to the TLS/`CONNECT` boundary that has always applied to them.
