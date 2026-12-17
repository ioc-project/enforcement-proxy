# Historical demo scenario - 20 October 2026: SRE sender authorization

**Retired, not runnable.** Rafael retired the SRE demo implementation on 2026-10-13;
the Financial Assistant demo was removed on 2026-10-14.
[ADR 0051](../decisions/0051-retire-shadi-flavor-for-oss.md) subsequently removed the
SHADi flavor and native MCP/SLIM integration from OSS on 2026-12-03. This page preserves
provenance and limitations, not setup instructions or a future delivery commitment.
Current runnable applications are [NOA and Example MAS](../../demos/README.md), using
Envoy or OpenShell. Removed `shadi` selections fail explicitly without fallback.

**Category: historical source.** ADRs
[0032](../decisions/0032-the-reference-demo-is-a-purpose-built-slim-mas.md) and
[0034](../decisions/0034-demo-profiles-and-permitted-claims.md) recorded the original
scenario and permitted claims.
[0041](../decisions/0041-shadi-sender-verifier-replaces-slim-relay.md) replaced its
middle relay with sender authorization; 0051 retires that implementation.

The [pre-retirement scenario](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/demos/scenario_oct_20.md)
preserves the original narration, diagram and runbook references. The
[historical SRE runbook](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/blob/6716e73/qualification/docker-compose/agentbridge-sre/README.md)
records the earlier implementation. Neither is an installation guide for this checkout.

## Delivery ownership

[ADR 0040](../decisions/0040-mas-lab-is-the-validation-venue.md) selected MAS-Lab as
the KPI venue. The recorded runs were local qualification, not a MAS-Lab run or measured
NOA KPI evidence. Historical assignments remain in the pinned record; current owners
and supported delivery scope are in [team assignments](../team-assignments.md) and the
[charter](../charter.md). This retired scenario does not create new release obligations.

## What is demonstrated

The historical integration held configured A2A sends at a trusted SHADi sender host,
submitted activity references to the shared Go core and CF, and applied the result
before direct SLIM transport. CF used a deterministic external CE, not production
semantic policy. Session correlation was sender-asserted; these results did not prove
payload-aware CASA policy, arbitrary-MAS adoption, MCP or LLM coverage.

## The MAS

The retired SRE application used triage/remediation agents, an HTTP UI and an independent
remediation execution counter. Receiver identity checks were not an external CF receiver
authorization gate. The original diagram's mediation-core/PostgreSQL audit path is also
historical: [ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md)
removed the proxy journal service, database, query APIs and UI. Current adapters deliver
directly to CFN; CF-owned schemas and stored historical records are not migrated or deleted.

## The four beats

The original script specified allow, block, CF outage and a separate containment probe.
The recorded 2026-10-08 campaign covered real CF/OXP allow, block and outage flows.
That record does not independently qualify the proposed containment beat. The original
sequence remains in the pinned scenario; there are no rehearsal commands for it here.

## What must be said out loud

1. Coverage was limited to configured A2A sends in the named historical revision.
2. There was no external receiver authorization gate.
3. Trusted hosts, credentials and explicit application steering were part of the boundary;
   no universal non-bypassability or zero-change adoption was established.
4. A containment probe was not CF enforcement and could not expand the mediation denominator.
5. Direct sender-to-receiver transport was not production MLS/security sign-off; the earlier
   relay's confidentiality rationale remains in ADR 0039.
6. Application-owned OXP publication was demo instrumentation, not black-box tracing or
   plaintext submission through the reference-only CF request.

## Evidence

The 2026-10-08 record reported real CF/OXP allow, block and CF-outage runs with a
deterministic demo CE. Independent remediation counters distinguished decisions from
execution. Authorization and linked replies were separate observations; neither a reply
nor a journal record established receiver enforcement. Zero observed loss in that run
was not a durability guarantee. Removed local audit APIs are not current evidence readers;
current delivery semantics are in [request log](../specs/request-log.md).

## What this demo does not show

- Current SHADi support, a retained native MCP/SLIM sender or a postponed release path.
- Production semantic CE decisions, universal containment, lossless audit or MLS sign-off.
- Governed MCP/LLM calls, group channels, modify/inject or Kubernetes qualification.
- Qualification of current Envoy/OpenShell revisions; each requires its own named evidence.

## What has to exist first

Historical prerequisites and commands are available only in the pinned runbook above.
For a current installation, use the [supported demo entry points](../../demos/README.md)
and their adapter-specific prerequisites. This scenario is not an active setup path.
