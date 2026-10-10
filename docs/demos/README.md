# Demos

Concrete demonstration scenarios — what is shown, in what order, with what said alongside it.

These are **source** documents, not generated views. A scenario's *shape* is settled in an ADR; this
directory holds the form that shape takes on the day. The two are kept apart deliberately: the
decision survives a change of date or venue, and the runbook does not.

## Index

| Scenario | Date | Shape settled by |
|---|---|---|
| [`scenario_oct_20.md`](scenario_oct_20.md) | 2026-10-20 | [decision 0032](../decisions/0032-the-reference-demo-is-a-purpose-built-slim-mas.md) and [0034](../decisions/0034-demo-profiles-and-permitted-claims.md) — scenario plus integration/semantic profiles |

## The rule every scenario here inherits

[Decision 0023](../decisions/0023-the-agentbridge-is-the-default-flavor.md) requires a demo to name
its **uncovered legs in the narrative, not a footnote**, and
[decision 0022](../decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md) forbids
letting *contained* be heard as *enforced*. Every document in this directory therefore carries a
*What must be said out loud* section and a *What this demo does not show* section. They are part of
the deliverable rather than presenter discretion, and a scenario without them is incomplete.

## Executable harnesses

- [SRE A2A/SLIM](../../demos/docker-compose/agentbridge-sre/README.md): deterministic allow/block
  scenarios and an explicitly separate optional containment probe.
- [Financial Assistant](../../demos/docker-compose/financial-assistant/README.md):
  `ADAPTER=shadi|envoy` selects sender-authorized SLIM hosts or HTTP A2A through
  Envoy, with the same UI, LLM-backed business logic and real CF/OXP fixture.
- [NOA MAS](../../demos/docker-compose/noa/README.md): upstream moderator and three
  specialists with the retained UI and native Observe OTLP. Envoy governs ingress,
  A2A, specialist MCP and all four agent LLM clients through declarative YAML.
  SHADi governs ingress/A2A; LLM/MCP remain direct in that profile. See
  [current requirements and evidence](../specs/noa-envoy-full-coverage.md).

The default governed A2A paths use direct trusted SHADi hosts and sender authorization;
Financial's Envoy option uses authenticated HTTP routes. Both share the journal/BFF.
The native MCP relay is retired. SHADi demo MCP/LLM legs remain ungoverned;
the NOA Envoy profile covers their configured HTTP routes.
See the [2026-10-08 live CF/OXP evidence](../../demos/shared/README.md), which is
separate from unit tests and does not establish production semantic CE qualification.
