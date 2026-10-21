# Issues and Risks

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-10-21T13:07:12Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Open

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2my` | Cognition Engine integration | blocked | P1 | jdiaconu | 2026-09-11 |
| `2my.3` | Item-level correlation key for the reference-only submit (trace_id is not enough) | blocked | P1 | rafaelsi | — |
| `2my.4` | Ingestion ordering for the reference-only submit | blocked | P1 | rafaelsi | — |
| `2my.5` | Reserve room for modify/inject in ioc.cf.enforcement.v1 so adding them later is non-breaking | blocked | P1 | rafaelsi | — |
| `2my.6` | Set the Enforcement call timeout from CF's aggregate verdict latency (CASA is an input) | blocked | P1 | jdiaconu | — |
| `8gt` | RISK: SLIM pulled into December rests on AGNTCY, with no engagement opened | open | P1 | copasseron | 2026-09-25 |
| `9fx` | RISK: modify/inject correctness has no analogue in an allow/block design | open | P1 | jdiaconu | — |
| `bpj` | RISK: latency on the live conversation path | open | P1 | jdiaconu | — |
| `goak.2` | Fix NOA policy-block response and adapter-aware UI evidence | in_progress | P1 | Rafael Silva (rafaelsi) | — |
| `2my.8` | Lift the modify/inject deferral: specify and implement the content-bearing dispositions | open | P2 | rafaelsi | — |
| `bnm1` | Investigate NOA positive-flow failures: LLM502 and sensitive tool-result match | open | P2 | — | — |
| `goak.4` | NOA UI: refresh API DNS after same-profile image recreation | open | P2 | — | — |
| `gxf` | DISAGREEMENT: does Cilium mediate, or only observe? | open | P2 | jdiaconu | — |
| `j5d` | Confirm charter KPI targets with Area leads | open | P2 | jdiaconu | — |
| `ses` | RISK: L9 message schema is still evolving | open | P2 | jdiaconu | — |
| `t5u` | RISK: the AgentBridge's 'Strong' non-bypassability rests on a SLIM subscription ACL we cannot find shipped | open | P2 | copasseron | — |
| `x8v` | Specify the supervisor's block form — docs give two incompatible mechanisms, neither specified | open | P2 | — | — |
| `4fo` | [Discussion] Cross-vendor / cross-org enforcement & trust boundaries | open | P3 | jdiaconu | — |
| `60tu` | Investigate intermittent parallel frontend E2E worker shutdown | open | P3 | — | — |
| `are` | [Discussion] Use cases / demos of integration | open | P3 | jdiaconu | — |
| `jyjt` | Investigate first UI API timeout after published SHADi Helm rollout | open | P3 | — | — |

## Deferred

None in this snapshot.

## Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j.6` | DECISION: mixed-transport mediation for SLIM MAS agent-to-LLM calls | closed | P1 | — | 2026-10-09 |
| `1oa` | Fix PR323 GitHub Actions failures after main alignment | closed | P1 | Rafael Silva (rafaelsi) | — |
| `2my.2` | [Discussion] Event-based real-time observability in OXP: CF subscribes, calls CEs, proxy applies — what does the disposition call carry? | closed | P1 | jdiaconu | — |
| `48o` | DECISION: an optional containment layer beside the AgentBridge, with SHADI as its first implementation | closed | P1 | jdiaconu | — |
| `8av` | Fix MCP network outage fixture status for ADR36 fail-open | closed | P1 | Rafael Silva (rafaelsi) | — |
| `8l8` | Respect CF deadline and cancellation while waiting for initial connection | closed | P1 | — | — |
| `8pu` | Verify shared Go mediation semantics across adapters | closed | P1 | jdiaconu | — |
| `93s` | Fix Envoy peer-binding integration on clean GitHub runners | closed | P1 | — | — |
| `98p` | DECISION: which deployment flavors does the December 2026 prototype carry? | closed | P1 | jdiaconu | — |
| `9a2` | DECISION: does the AgentBridge need a sandbox, or does SLIM alone suffice? | closed | P1 | jdiaconu | — |
| `a37q` | Reload Compose Envoy after preparing selected filter and Wasm images | closed | P1 | Rafael Silva (rafaelsi) | — |
| `cimv` | Preserve SHADi timeout application evidence and bound authorization response | closed | P1 | Rafael Silva (rafaelsi) | — |
| `cuma` | Fix GHA frontend ARM64 build and Beads GitHub transient failures | closed | P1 | Rafael Silva (rafaelsi) | — |
| `hx4f` | Isolate NOA launcher tests from workflow image environment | closed | P1 | Rafael Silva (rafaelsi) | — |
| `iwy` | Reject local CF metadata validation errors regardless of failure posture | closed | P1 | — | — |
| `jgp` | Publish and verify recovered Beads state across checkouts | closed | P1 | — | — |
| `k1t` | DECISION: the mediation adapter is the only per-flavor component, and the SLIM one is the AgentBridge | closed | P1 | jdiaconu | — |
| `nhg` | Fix CFN registration and audit database bootstrap for demos | closed | P1 | Rafael Silva (rafaelsi) | — |
| `pvoc` | Persist the final policy-ce decision after content evaluation | closed | P1 | Rafael Silva (rafaelsi) | — |
| `qmp.3` | Which Envoy integration path hosts a Rust mediation core | closed | P1 | jdiaconu | — |
| `sef` | DECISION: the AgentBridge is the default flavor and December's lead deliverable | closed | P1 | jdiaconu | — |
| `ukb` | Verify remaining CI integration coverage and document fork limitations | closed | P1 | — | — |
| `w694` | Report applied SHADi outcomes and fix isolated NOA delegation failures | closed | P1 | Rafael Silva (rafaelsi) | — |
| `x3h` | DISAGREEMENT: should the proxy ever decide, or only apply? | closed | P1 | jdiaconu | 2026-09-04 |
| `xu8` | Remove static passwords from disposable integration databases | closed | P1 | Rafael Silva (rafaelsi) | — |
| `076a` | Generate development CA certificates accepted by strict X.509 clients | closed | P2 | Rafael Silva (rafaelsi) | — |
| `0w8` | Date inversion: M1 (-qmp.1, 2026-09-04) is due before its blocker -2my.1 (2026-09-11) | closed | P2 | jdiaconu | — |
| `2my.7` | Specify the 'extra' headers/metadata envelope in the Enforcement request | closed | P2 | rafaelsi | — |
| `5uh` | GitHub Action: sync Beads issues to GitHub Issues | closed | P2 | — | — |
| `7zig` | Fix Rust formatting failure in SHADi session carrier test | closed | P2 | Rafael Silva (rafaelsi) | — |
| `gql` | DECISION: mediate inside AGNTCY's agentbridge as a second AgentBridge mode? | closed | P2 | jdiaconu | — |
| `jfb9` | Prevent PostgreSQL probe timeouts from restarting a healthy local deployment | closed | P2 | Rafael Silva (rafaelsi) | — |
| `ky1` | Preserve final audit evidence after local veto, cancellation or teardown | closed | P2 | — | — |
| `n6yr` | NOA demo bootstrap registers the MAS agents in the CFN | closed | P2 | — | — |
| `nqbn` | Investigate live polling on dashboard and audit lists | closed | P2 | Rafael Silva (rafaelsi) | — |
| `p6g` | DISAGREEMENT: is the interceptor SDK a data path or a product? | closed | P2 | — | — |
| `s9lx` | Align NOA UI planner and conversation card heights | closed | P2 | Rafael Silva (rafaelsi) | — |
| `slj` | Settle the route table's item_kind vocabulary and correct the sample | closed | P2 | Rafael Silva (rafaelsi) | — |
| `t9w` | Allow filtering audit records with unspecified returned disposition | closed | P2 | — | — |
| `v77` | Fix Envoy journal healthcheck panic | closed | P2 | — | — |
| `ypu` | Do not mark Envoy local reset or timeout replies as completed upstream responses | closed | P2 | — | — |
| `z1x` | Honor cancellation and release native resources in local A2A compatibility server | closed | P2 | — | — |
| `11l` | RISK: Beads hooks are not installed consistently across clones | closed | P3 | — | — |
| `ezb` | [Discussion] Consuming fabric collective context for enforcement | closed | P3 | — | — |
| `our` | RISK: missing repository quality-gate CI | closed | P3 | — | — |
| `qj3` | docs/README.md says architecture.md describes 'the three bands'; architecture.md says 'Two bands' | closed | P3 | jdiaconu | — |
