# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-10-19T08:50:20Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

80 active, 17 blocked, 10 deferred and 211 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Accepted ADR 0037 returns automatic injection to planned work after the explicit path and keeps it outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `19rk` | PR 333: repair GHA workspace, hermetic fixtures, UI races and runner isolation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.1` | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.3` | Implement Istio MAS adoption operator and Helm package | in_progress | P1 | rafaelsi | — |
| `goak` | NOA Envoy: govern all A2A, MCP and LLM requests | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `goak.2` | Fix NOA policy-block response and adapter-aware UI evidence | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `nke` | Align AgentVerifier replacement with main and qualify demos | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `p5r` | Add Envoy flavour to internal NOA A2A demo | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `s36` | Envoy/Kubernetes black-box activity publication | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `tzm9` | NOA PoC phases 1 and 2 with Fake CE only | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `hy1` | Consolidate NOA into one A2A MAS demo with SHADi and Envoy flavours | in_progress | P2 | Rafael Silva (rafaelsi) | — |

## Ready P1 Work

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2ex` | Agree workspace_id and mas_id at the IoC portfolio level, not per-contract | open | P1 | jdiaconu | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `9xf.2` | Operator discovery + sidecar injection — bring a MAS under mediation with no application change | open | P1 | copasseron | — |
| `9xf.2.2` | Amend Istio outbound identity after measured phase-zero incompatibility | open | P1 | — | — |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `goak.19` | Demo: depend on the CF stack and keep only the enforcement-specific services | open | P1 | — | — |
| `xw9` | Sync with Pavan: how the proxy observes trace_id to coordinate spans | open | P1 | jdiaconu | — |

## Recently Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `7aal` | Specify configurable audit persistence destinations and Settings API (ADR 0043) | closed | P2 | Rafael Silva (rafaelsi) | — |
| `wfe4` | Move the Fake CE to cisco-eti/ioc-scale-cf-demo-ce | closed | P2 | — | — |
| `goak.18` | Demo: run the NOA Envoy demo on the published application image and drop Dockerfile.mas | closed | P1 | — | — |
| `goak.21` | Demo: replace the Go bootstrap container with a host-side Python script | closed | P2 | — | — |
| `goak.22` | Demo: one compose layer for the common NOA services; shared/compose removed | closed | P3 | — | — |
| `epdq` | CF: serve the NOA A2A MAS and complete the envoy flavor | closed | P2 | — | — |
| `goak.15` | MCP realtime event span differs from the carrier span the proxy submits | closed | P2 | — | — |
| `pcj8` | NOA: MCP and LLM content evaluation has no pre-decision evidence | closed | P2 | — | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
