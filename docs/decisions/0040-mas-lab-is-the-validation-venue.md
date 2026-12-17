# 0040 — MAS-Lab is the validation venue, and NOA is the design-partner use case

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific scope below. Its dated rationale/evidence remains
> historical; the supported adapters are Envoy and OpenShell. Other decisions in this
> record are unchanged except where separately amended.

> Current scenario clarification — 2026-10-28: Rafael accepted NOA as the reference
> scenario and closed `58t.1`. The SRE-scenario references below describe the earlier plan.
> MAS-Lab remains the validation venue; its run and protocol KPI reporting remain pending
> in `58t.8`/`58t.9`. See the [current charter](../charter.md).

**Status:** Accepted — 2026-10-08 by Jean (`jdiaconu`). **Amends:**
[0032](0032-the-reference-demo-is-a-purpose-built-slim-mas.md) by answering its open venue and
design-partner thirds (the scenario stands), and the charter's KPI scope. Answers `-40p` and the
rest of `-are`. KPI target values and Area sign-off stay in `-j5d`.

## Context

`-are` and `-40p` have been open since 2026-07-28. 0032 settled the scenario: a purpose-built
two-agent SRE MAS, mediated by the AgentBridge relay. It left three things open: the venue (Mycelium
or MAS-Lab), the tie to a design partner, and a measurable definition of each charter KPI inside the
scenario. [0034](0034-demo-profiles-and-permitted-claims.md) named the integration and semantic
profiles, and [0035](0035-proposed-delivery-sequencing.md) fixed per-flavor, per-protocol KPI
denominators. The charter requires baselines to be measured on a named environment and revision,
and none was named.

A status report on 2026-10-08 filed this question under GitHub #287. That issue is `-8gt`, the
AGNTCY engagement risk. The venue question lives in `-are` (#234) and `-40p` (#229), and `-8gt` is
not affected by this decision.

| Candidate | What it offers | What it costs |
|---|---|---|
| **MAS-Lab** | Core-area environment for exercising multi-agent systems | As reported by the owner on 2026-10-08: engaged, and able to host SLIM, CFN and OXP or reach shared instances. Not yet confirmed by a run |
| **Mycelium** | The IoC reference implementation and playground | No recorded SLIM/CFN/OXP readiness, contact or engagement |
| **Local Compose / `ioc-scale-cf-deployment`** | Already runs every harness against real CFN and OXP | The team's own development ground; validates nothing outside it |

## Decision

1. **MAS-Lab is the single venue** where the charter KPIs are measured and where M8's AgentBridge
   demo runs. Its engagement and hosting capacity are recorded as the owner reported them on
   2026-10-08. The named counterpart has not yet been recorded in this repository.
2. **Mycelium has no December role.** It is not rejected on merit: nothing recorded supports it as a
   venue. Reconsider after December.
3. **Local Compose remains the development and regression environment.** Results from it are not KPI
   evidence.
4. **The SRE scenario carries the KPIs.** It is deterministic, needs no LLM, can be replayed and has
   an independent upstream outcome on the remediation agent, which are the properties the
   definitions below depend on.
5. **NOA is the design-partner use case.** On 2026-10-08 the owner reported that the owners of the
   NOA trip planner agreed to be named as the **internal** design partner. The narrative cites the
   NOA use case: a real LLM moderator delegating to a schedule specialist over A2A/SLIM through the
   AgentBridge ([harness](../../qualification/docker-compose/noa/README.md)). NOA is not measured for KPIs.
   It runs with this repository's `sample-overlay/`, which changes its source for OTel publication
   and enforcement, with MLS and native source authentication disabled and a deterministic Fake CE
   rule. It is a white-box, modified MAS and must not be presented as unmodified third-party
   software or as an external customer.

### KPI definitions inside the scenario

An **item** is one A2A `SendMessage` delegation from the triage agent to the remediation agent. The
test set is enumerated before the run, with each item's expected disposition. Every run records the
venue, revision, deployed versions, fixture, `SLIM_REQUIRE_MLS` and listener mode
([0039](0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md)), and its 0034 profile.

| KPI | Measured at MAS-Lab as | Target |
|---|---|---|
| Mediation coverage | Denominator: the test-set items in the triage agent's own send log. Numerator: those with a final audit record. Decision failures count as mediated but are reported separately | 100% |
| Disposition fidelity | Per item, the returned disposition in the audit record compared with the remediation agent's own count of executions: allow ⇒ exactly one, block or fail-closed ⇒ zero | 100%; zero upstream calls for denied items |
| Added latency | Triage-side p50/p95/p99 end-to-end delegation latency, mediated, against the same test set with the triage agent pointed directly at the remediation agent, on the same venue, revision and CE | Numeric target in `-j5d` |
| Evidence completeness | Exactly one final record per item through `GET /v1/audit-records`, no duplicates, and zero journal drops or delivery failures for the run | 100%; zero observed drops |
| Time to first enforcement | Not measured: the SDK target is unscheduled. Disclosed as excluded | — |
| Enforcing-tier consumers | A production CE (CASA or Detective Investigations), selected by CFN, blocks the scenario's blocked action and allows the allowed one, evaluated on the action's content (0034 semantic profile). Fake CE runs do not count | At least one CE |

AgentBridge native MCP and Envoy HTTP are committed protocols under 0035, but the SRE scenario does
not exercise them. They are measured at MAS-Lab with the same definitions over their own
independently enumerated item sets. Defining those sets is owed by M8 (`-58t.7`).

### Rejected

- **Mycelium as the venue.** No recorded readiness, contact or SLIM support on which to fix a venue.
- **Both venues, with roles.** Two venues would double qualification for a three-person team, and
  one venue can host both the measurement and the demo.
- **Local Compose as the KPI venue.** Fastest, but it validates nothing outside the team's own
  environment.
- **NOA as the KPI scenario.** It depends on an LLM gateway, a sibling deployment, private module
  access and our overlay. Its moderator chooses tools through an LLM, so a deterministic test set
  would rest on a regression-only endpoint.

## Consequences

- `-are` is answered: the scenario by 0032, and the venue, partner tie and KPI definitions here. The
  charter and the roadmap generator record them. `-40p` and `-58t.1` are updated to match.
- MAS-Lab's hosting capacity remains a reported fact until the first deployed run there. Standing up
  and qualifying the scenario at MAS-Lab is a prerequisite already implied by M8's "venue/KPI
  evidence" criterion, and it should be tracked explicitly under `-58t`.
- The narrative may claim a named internal design partner. It may not claim external validation,
  third-party compatibility from NOA, or semantic enforcement from Fake CE runs.
- No flavor, date or coverage boundary changes.
