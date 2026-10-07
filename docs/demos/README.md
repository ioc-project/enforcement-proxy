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
- [Financial Assistant](../../demos/docker-compose/financial-assistant/README.md): HTTP-to-A2A/SLIM
  adapter and LLM-backed workers; destination-label fixture decisions.
- [NOA ingress](../../demos/docker-compose/noa-trip-planner/README.md): real deployment NOA;
  caller-owned OTel proposal, CFN/Fake CE/OXP allow/block and database correlation.
- [NOA internal A2A](../../demos/docker-compose/noa-a2a/README.md): real sample moderator and schedule
  specialist, application-owned OTel proposal, scoped content fixture, live and
  deterministic allow/block and isolated fail-closed checks. Local tools and
  non-MLS compatibility are explicit limits; AgentBridge black-box is not included.
- Native MCP/SLIM tools: `make demo-mcp-verify`, using the disposable
  [integration runner](../../scripts/README.md) and explicit CF/journal doubles.

The A2A harnesses use one SLIM routing node, distinct relay identities and the shared journal/BFF.
Their availability and unit tests do not close deployed qualification `-02j.9`.
Neither a fixture nor proposed direct-content ADRs establish semantic enforcement.
