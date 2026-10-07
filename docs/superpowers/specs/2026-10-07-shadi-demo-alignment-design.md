# Hosted SHADi/SLIM demo alignment

Design for user review; not an implementation or qualification claim.

## Purpose and constraints

Make the business demos exercise the experimental hosted SHADi adapter introduced
by PR 323, rather than place different architectures under the same SHADi label.
Preserve scenario behaviour, terminal flow visibility and main's explicit
`container_name` values. Change only this proxy repository, including its
demo-local NOA overlays. Do not change CFN, CF deployment or sample-app checkouts.
Do not commit, push, delete volumes or change production release commitments.

The existing Financial SHADi and Envoy live suites passed on 2026-10-07;
their evidence is in `demos/shadi/financial-assistant/VALIDATION.md`.
SRE and NOA have not yet been qualified against the new hosted flow.

## Choice

Reuse and generalize the existing minimal trusted Rust SHADi demonstration host
and the Go `ioc-shadi-hooks` service. Keep business adapters separate and reuse
the existing core, CF client, controller, PostgreSQL and Explorer.

Alternatives considered: retaining each demo's Go relay is a useful regression
but does not test hosted sender/receiver hooks; copying the Financial host into
each demo creates divergent security and publication paths. A shared host with
small scenario adapters is preferred. The supported Go relay remains available
and its backend tests are not removed.

No single central SHADi router is introduced. Each hosted endpoint owns its
identity, credentials and worker boundary; one Go hook service can evaluate
the configured routes for the selected demo.

## Common message flow

1. The existing UI/API passes the user's input and workflow parent to the trusted
   host; it does not select ALLOW or BLOCK.
2. The trusted application host publishes the exact proposed message through
   the OTel SDK to the collector/OXP and waits for bounded visibility. It creates
   one child activity per mediated edge and preserves the workflow trace.
3. The pinned SHADi sender hook submits metadata-only authorization to the Go
   hook service over mTLS before SLIM transport.
4. The receiver hook supplies DID-verified plaintext before business execution.
   Both hooks preserve the same activity reference for that edge.
5. Go invokes the unchanged CFN reference-only contract. The shared deterministic
   Fake CE retrieves the scoped payload from OXP and returns a demonstration
   decision. Go neither publishes activities nor reads OXP.
6. Only explicit allow permits execution. Missing context, identity mismatch,
   unsupported disposition, timeout and CF failure prevent execution. Errors are
   distinguished from a returned policy block.
7. Authorization-only records reach the existing journal asynchronously.
   Applied outcome and upstream execution remain unspecified for hooks;
   independent destination evidence establishes actual execution.

Preserve the experimental fork pin `ae3be834c8203e339403c2600cd082d3d0f62a3d`.
This is not supported upstream SHADi main, production CASA or a release security
qualification. Worker containment and transport identity are separate claims.

## Scenario scope

| Profile | Mediated operation | Independent execution evidence |
| --- | --- | --- |
| Financial SHADi | Chat to advisor; advisor to credit/fraud | Worker execution events; MCP/LLM remain real |
| Financial Envoy | Existing HTTP counterpart | Existing destination execution events |
| SRE hosted | Triage to remediation | Remediation-side execution events/counter |
| NOA ingress hosted | Caller to planner adapter | Adapter-side `/ask` HTTP-attempt counter |
| NOA internal A2A hosted | Existing schedule-enforcement delegation | Schedule destination execution counter |
| Native NOA interoperability | Existing pinned protocol compatibility probe | Probe assertions; no hosted enforcement claim |

SRE keeps the safe restart and risky production-database scale-to-zero examples.
NOA keeps the real `/ask` request/response, question and conversation identity;
the internal profile keeps its current schedule-delegation scope. Do not claim
coverage of every NOA internal tool, agent, HTTP request or LLM call. Financial
MCP and LLM interactions remain functional but outside A2A hook enforcement.

The NOA application is not replaced by a fake planner. Trusted-host network
operations remain outside sandboxed decision workers; any external NOA process
not inside the host's sandbox is explicitly documented as such.

## Implementation boundaries

Extract shared transport, mTLS, DID, activity publication and worker primitives
from the Financial host into demo-shared components. Keep Financial workflow
logic, SRE remediation and NOA HTTP/delegation logic in scenario adapters.
Preserve current UI entry points and payload semantics with narrow wrappers.

Generate per-endpoint credentials and explicit permitted-route mappings using
shared configuration helpers. Never derive trusted identity from payloads.
Retain current MAS/source/destination identifiers unless a new hosted endpoint
requires an explicitly mapped identity; test that mapping against OXP/CFN.

Launchers start only required dependencies, including the official OXP schema
initializer on fresh volumes. Profiles run sequentially because fixed container
names and published ports overlap. Switching preserves data and does not use
`down -v`. Keep explicit platforms for locally built images and preserve the
main-style names, including existing `ioc-scale-demo-*` and CF `ioc-scale-*`.

No legacy coexistence or migration subsystem is added. Legacy Go adapter tests
remain regressions; business demos select the hosted path as their default.

## Acceptance and evidence

Before changing behaviour, add failing tests for shared host configuration,
route closure, identity mappings, canonical payload binding, scenario adapters
and explicit Compose names. Re-run Go/Rust/Python, UI and configuration suites.

For each hosted business flow, run live ALLOW, content BLOCK, forced receiver
denial, CF unavailable and OXP unavailable cases. ALLOW must execute exactly the
expected destinations; every denial/failure must show zero destination attempts.
Exercise concurrent requests without context crossover and recovery after
outage. Check mTLS, forged identity/unauthorized route and applicable kernel
containment probes, without overstating their security scope.

Match durable authorization records to OXP API and native ClickHouse trace/span
IDs, exact canonical message bytes/hash and SDK provenance. Sender records must
not contain plaintext. Receiver captures must match the actual verified L9
envelope payload. Check journal failures/drops rather than assume audit delivery.

Re-run Financial SHADi and Envoy after extraction, both NOA profiles, SRE and
native interoperability. Save revision/dirty state, pinned image IDs, commands,
traces, independent counts and failed cases in ignored local evidence artifacts
and summarize verified results in canonical demo documentation. A failed or
blocked suite is reported by name; unit tests never substitute for live E2E.

## Review boundary

This document records the proposed extension already discussed in chat. Review
approval permits writing the detailed implementation/test plan; implementation
starts after that plan is reviewed. Existing Financial runtime validation does
not qualify SRE/NOA or authorize changes to sibling repositories.
