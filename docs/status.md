# Status

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-10-20T13:28:05Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Summary

83 active, 17 blocked, 10 deferred and 229 closed records.

Accepted ADR 0035 sets December 15 delivery to AgentBridge and Kubernetes/Envoy via explicit manifests; supervisor remains deferred. Accepted ADR 0037 returns automatic injection to planned work after the explicit path and keeps it outside the December gate. Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) for AgentBridge delivery, shared-core/security and contract/audit responsibilities.

## In Progress

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `19rk` | PR 333: repair GHA workspace, hermetic fixtures, UI races and runner isolation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `7rdi` | Launch an isolated NOA SHADi Compose demo from main | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.1` | Qualify Istio Go/Wasm and identity before Kubernetes infrastructure implementation | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `9xf.2.3` | Implement Istio MAS adoption operator and Helm package | in_progress | P1 | rafaelsi | — |
| `goak` | NOA Envoy: govern all A2A, MCP and LLM requests | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `goak.2` | Fix NOA policy-block response and adapter-aware UI evidence | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `nke` | Align AgentVerifier replacement with main and qualify demos | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `p5r` | Add Envoy flavour to internal NOA A2A demo | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `q8vq` | Align Kubernetes NOA setup with Compose across lifecycle and traffic | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `s36` | Envoy/Kubernetes black-box activity publication | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `tzm9` | NOA PoC phases 1 and 2 with Fake CE only | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `w694` | Report applied SHADi outcomes and fix isolated NOA delegation failures | in_progress | P1 | Rafael Silva (rafaelsi) | — |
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
| `q8vq.2` | Resolve PR 347 conflicts and merge current main | closed | P2 | Rafael Silva (rafaelsi) | — |
| `q8vq.1` | Align NOA image selectors with CF deployment demo overlays | closed | P2 | Rafael Silva (rafaelsi) | — |
| `vgd0` | NOA Kubernetes SHADi Compose parity | closed | P2 | Rafael Silva (rafaelsi) | — |
| `erid` | Qualify native NOA demo on Minikube | closed | P1 | Rafael Silva (rafaelsi) | — |
| `d1uk` | Organize NOA Kubernetes documentation and rename operator command | closed | P2 | Rafael Silva (rafaelsi) | — |
| `993t` | Align Kubernetes branch with main and replace retired Financial demo with NOA | closed | P2 | Rafael Silva (rafaelsi) | — |
| `xxf7` | Publish audit persistence implementation PR | closed | P2 | Rafael Silva (rafaelsi) | — |
| `e0pu` | Clarify audit storage Settings card and sheet | closed | P2 | Rafael Silva (rafaelsi) | — |

See [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).
