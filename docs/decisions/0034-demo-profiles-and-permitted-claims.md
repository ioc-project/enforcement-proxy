# 0034 — Demo profiles and permitted claims

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific scope below. Its dated rationale/evidence remains
> historical; the supported adapters are Envoy and OpenShell. Other decisions in this
> record are unchanged except where separately amended.

> Current scenario clarification — 2026-10-28: Rafael accepted NOA as the reference
> scenario and closed `58t.1`. The SRE-scenario references below describe the earlier plan.
> MAS-Lab remains the validation venue; its run and protocol KPI reporting remain pending
> in `58t.8`/`58t.9`. See the [current charter](../charter.md).

**Status:** Accepted — 2026-09-17, as part of the user-authorized documentation reconciliation.
**Amends:** [0032](0032-the-reference-demo-is-a-purpose-built-slim-mas.md) on CE requirements,
demonstration profiles and evidence. The two-agent SRE scenario and coverage boundary remain.
Tracked by `-02j.9`, `-58t` and `-are`.

## Context

ADR 0032 required a real CF and real CE for any demonstration. The subsequently merged scenario
allows a deterministic Fake CE behind real CF for OpenMic. The implementation branch evaluates a
destination label, not the SRE action body. This proves transport and decision plumbing but does
not prove that a guardrail understood the difference between two remediation actions.

## Decision

There are two named profiles:

| Profile | Decision source | Permitted claim |
|---|---|---|
| Integration | Real CF invoking a deterministic external CE | Relay, CF orchestration boundary, explicit allow/block, failure posture and audit behavior |
| Semantic enforcement | Real CF invoking a CE with the exact action and required context | The specified content-dependent policy was evaluated and enforced |

A deterministic external CE is permitted in the integration demo and must be disclosed. It does
not move policy into the proxy. A mock CF remains a development/test fixture, not evidence that
CF integration works. Neither profile alone proves arbitrary-MAS compatibility, non-bypassability,
MCP support, group mediation, agent egress control or production readiness.

The integration profile has three mandatory release beats: allow, explicit block and fail-closed
CF failure. Assert upstream invocations independently of the proxy's audit claim: one for the
allow beat and zero for each denied beat. Check final record fields and zero observed journal
drops. An audit-only assertion cannot independently prove non-invocation.

SHADI containment is an optional, separately labelled demonstration. No containment beat is
claimed until its sandbox is actually deployed and tested; containment is not a CF disposition.
The broader optional-containment decision and its schedule remain unchanged.

## Consequences

The current demo branch is integration-profile work. Its destination-based fixture must not be
presented as content-aware authorization. Record the code revision, deployed versions, fixture,
commands and results for any end-to-end claim. Compilation or unit tests are not runtime proof.
The semantic profile is gated on the content/identity agreement proposed in
[0033](0033-content-availability-and-item-identity-before-enforcement.md).
No delivery date, production coverage boundary or three-flavor December commitment changes here.
