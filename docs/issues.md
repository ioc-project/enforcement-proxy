# Issues and Risks

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-17T14:52:40Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Open

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `e4hu` | RISK: OpenShell middleware is a research-preview, HTTP/1.x-only contract | open | P1 | copasseron | — |
| `gxf` | DISAGREEMENT: does Cilium mediate, or only observe? | open | P2 | jdiaconu | — |
| `j5d` | Confirm charter KPI targets with IoC leads | open | P2 | jdiaconu | — |
| `ses` | RISK: L9 message schema is still evolving | open | P2 | jdiaconu | — |
| `y4md` | Investigate Docker inspection deadlines during concurrent MAS enrollment | open | P2 | — | — |
| `4fo` | [Discussion] Cross-organization trust for supported enforcement profiles | open | P3 | jdiaconu | — |

## Deferred

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `2my.5` | Reserve future content-bearing disposition fields with CF | deferred | P1 | rafaelsi | — |
| `9fx` | RISK: correctness of future modify/inject dispositions | deferred | P1 | jdiaconu | — |
| `2my.8` | Specify and implement modify/inject if the deferral is lifted | deferred | P2 | rafaelsi | — |

## Resolved

| ID | Work | State | Priority | Assignee | Due |
|---|---|---|---|---|---|
| `02j.6` | DECISION: mixed-transport mediation for SLIM MAS agent-to-LLM calls | closed | P1 | copasseron | 2026-10-09 |
| `18ba` | Publish main Beads export automatically without stale Dolt or unintended reopening | closed | P1 | rafaelsi | — |
| `1oa` | Fix PR323 GitHub Actions failures after main alignment | closed | P1 | Rafael Silva (rafaelsi) | — |
| `2my` | Base integration with CF-mediated Cognition Engine decisions | closed | P1 | rafaelsi | 2026-09-11 |
| `2my.2` | [Discussion] Event-based real-time observability in OXP: CF subscribes, calls CEs, proxy applies — what does the disposition call carry? | closed | P1 | jdiaconu | — |
| `2my.3` | Exact activity correlation in the published Enforcement request | closed | P1 | rafaelsi | — |
| `2my.4` | Agree pre-decision evidence availability and missing-context behavior | closed | P1 | rafaelsi | — |
| `2my.6` | Set the Enforcement call timeout from CF's aggregate verdict latency (CASA is an input) | closed | P1 | rafaelsi | — |
| `3tjw` | Bound publication runner disk usage between multi-arch images | closed | P1 | Rafael Silva (rafaelsi) | — |
| `48o` | DECISION: an optional containment layer beside the AgentBridge, with SHADI as its first implementation | closed | P1 | jdiaconu | — |
| `4q0t` | Track rustls alerts blocked by pinned SLIM/MLS crypto dependencies | closed | P1 | — | — |
| `4q9l` | Preserve MCP startup dependency ordering in native OpenShell adoption | closed | P1 | Rafael Silva (rafaelsi) | — |
| `8av` | Fix MCP network outage fixture status for ADR36 fail-open | closed | P1 | Rafael Silva (rafaelsi) | — |
| `8gt` | RISK: upstream SLIM/SHADi support and production security remain unconfirmed | closed | P1 | copasseron | 2026-09-25 |
| `8l8` | Respect CF deadline and cancellation while waiting for initial connection | closed | P1 | — | — |
| `8pu` | Verify shared Go mediation semantics across adapters | closed | P1 | jdiaconu | — |
| `93s` | Fix Envoy peer-binding integration on clean GitHub runners | closed | P1 | — | — |
| `98p` | DECISION: which deployment flavors does the December 2026 prototype carry? | closed | P1 | jdiaconu | — |
| `9a2` | DECISION: does the AgentBridge need a sandbox, or does SLIM alone suffice? | closed | P1 | jdiaconu | — |
| `a37q` | Reload Compose Envoy after preparing selected filter and Wasm images | closed | P1 | Rafael Silva (rafaelsi) | — |
| `bpj` | RISK: latency on the live conversation path | closed | P1 | rafaelsi | — |
| `cimv` | Preserve SHADi timeout application evidence and bound authorization response | closed | P1 | Rafael Silva (rafaelsi) | — |
| `cuma` | Fix GHA frontend ARM64 build and Beads GitHub transient failures | closed | P1 | Rafael Silva (rafaelsi) | — |
| `f418` | Fence Minikube readiness on the current canonical identity revision | closed | P1 | Rafael Silva (rafaelsi) | — |
| `goak.2` | Fix NOA policy-block response and adapter-aware UI evidence | closed | P1 | Rafael Silva (rafaelsi) | — |
| `hx4f` | Isolate NOA launcher tests from workflow image environment | closed | P1 | Rafael Silva (rafaelsi) | — |
| `i34y` | Address PR 365 lifecycle isolation and review feedback | closed | P1 | Rafael Silva (rafaelsi) | — |
| `iu1h` | Fix remaining PR365 retirement ownership and watch gaps | closed | P1 | Rafael Silva (rafaelsi) | — |
| `iwy` | Reject local CF metadata validation errors regardless of failure posture | closed | P1 | — | — |
| `jck5` | Reject conflicting node-guard installers before host mutation | closed | P1 | copasseron | — |
| `jcry` | Close Envoy protected-route bypasses and verify SHADi/OpenShell boundaries | closed | P1 | Rafael Silva (rafaelsi) | — |
| `jgp` | Publish and verify recovered Beads state across checkouts | closed | P1 | — | — |
| `k1t` | DECISION: the mediation adapter is the only per-flavor component, and the SLIM one is the AgentBridge | closed | P1 | jdiaconu | — |
| `k3ds` | Import the SHADi host cache in its own native build step | closed | P1 | Rafael Silva (rafaelsi) | — |
| `kwak` | Scope Kubernetes leader election to installation identity | closed | P1 | copasseron | — |
| `lotg` | Migrate or disable legacy response-gate demo defaults after SDK output transition | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lqyw.10` | Recover SHADi Pods after lost credential installation acknowledgement | closed | P1 | Rafael Silva (rafaelsi) | — |
| `lvt1` | Remove deleted Go identity shim from NOA Minikube native build | closed | P1 | Rafael Silva (rafaelsi) | — |
| `m75b` | Allow main cold native adapter build to finish | closed | P1 | Rafael Silva (rafaelsi) | — |
| `nhg` | Fix CFN registration and audit database bootstrap for demos | closed | P1 | Rafael Silva (rafaelsi) | — |
| `noav` | Fence informational responses before enabling the A2A response gate | closed | P1 | Rafael Silva (rafaelsi) | — |
| `o8o7` | Publish qualified native OCI images without QEMU rebuilds | closed | P1 | Rafael Silva (rafaelsi) | — |
| `pvoc` | Persist the final policy-ce decision after content evaluation | closed | P1 | Rafael Silva (rafaelsi) | — |
| `qe6h` | Select host identity CLI in SHADi protocol fixture | closed | P1 | Rafael Silva (rafaelsi) | — |
| `qmp.3` | Which Envoy integration path hosts a Rust mediation core | closed | P1 | rafaelsi | — |
| `sef` | DECISION: the AgentBridge is the default flavor and December's lead deliverable | closed | P1 | jdiaconu | — |
| `sm8v.1` | Restrict managed Compose internal port exposure | closed | P1 | copasseron | — |
| `sm8v.2` | Scope CE stop to the configured service | closed | P1 | copasseron | — |
| `sm8v.3` | Bind CLI receipts to actual Docker engine identity | closed | P1 | copasseron | — |
| `sm8v.4` | Promote the exact qualified run image digests | closed | P1 | copasseron | — |
| `ukb` | Verify remaining CI integration coverage and document fork limitations | closed | P1 | rafaelsi | — |
| `uoan` | Qualify Sample response gates and accept disabled IPv6 metadata | closed | P1 | Rafael Silva (rafaelsi) | — |
| `vw0c` | Resolve current Dependabot vulnerability alerts across main manifests | closed | P1 | Rafael Silva (rafaelsi) | — |
| `w694` | Report applied SHADi outcomes and fix isolated NOA delegation failures | closed | P1 | Rafael Silva (rafaelsi) | — |
| `x3h` | DISAGREEMENT: should the proxy ever decide, or only apply? | closed | P1 | jdiaconu | 2026-09-04 |
| `xu8` | Remove static passwords from disposable integration databases | closed | P1 | Rafael Silva (rafaelsi) | — |
| `yb4e` | Fix PR 365 integration runner disk exhaustion | closed | P1 | Rafael Silva (rafaelsi) | — |
| `ymel` | Patch Vite in the NOA qualification UI for Dependabot alert 445 | closed | P1 | Rafael Silva (rafaelsi) | — |
| `z1vz` | Stabilize native OpenShell readiness qualification under CI load | closed | P1 | Rafael Silva (rafaelsi) | — |
| `z5or` | Fix Envoy PR 396 offline review regressions | closed | P1 | Rafael Silva (rafaelsi) | — |
| `076a` | Generate development CA certificates accepted by strict X.509 clients | closed | P2 | Rafael Silva (rafaelsi) | — |
| `0w8` | Date inversion: M1 (-qmp.1, 2026-09-04) is due before its blocker -2my.1 (2026-09-11) | closed | P2 | jdiaconu | — |
| `2ji1` | Minikube digest-pinned image load reports success without populating node cache | closed | P2 | Rafael Silva (rafaelsi) | — |
| `2my.7` | Specify the 'extra' headers/metadata envelope in the Enforcement request | closed | P2 | rafaelsi | — |
| `5uh` | GitHub Action: sync Beads issues to GitHub Issues | closed | P2 | rafaelsi | — |
| `7jmt` | Refresh SHADi MAS base image and bound observation error diagnostics | closed | P2 | Rafael Silva (rafaelsi) | — |
| `7yzq` | Native MCP SHADi blocked calls lose linked response observations | closed | P2 | — | — |
| `7zig` | Fix Rust formatting failure in SHADi session carrier test | closed | P2 | Rafael Silva (rafaelsi) | — |
| `8lj0` | Keep native demo registries available across imports and Pod replacement | closed | P2 | copasseron | — |
| `betn` | Make NOA CFN audit pagination stable during concurrent append | closed | P2 | Rafael Silva (rafaelsi) | — |
| `bnm1` | Investigate NOA positive-flow failures: LLM502 and sensitive tool-result match | closed | P2 | — | — |
| `e9qj` | Correct recovered SHADi audit status and obsolete Minikube backend documentation | closed | P2 | Rafael Silva (rafaelsi) | — |
| `fd0o` | Align generated Compose TLS with strict peer-binding resumption requirements | closed | P2 | Rafael Silva (rafaelsi) | — |
| `g9x5` | Restore the six-second CE offline threshold in managed deployments | closed | P2 | Rafael Silva (rafaelsi) | — |
| `goak.4` | NOA UI: refresh API DNS after same-profile image recreation | closed | P2 | rafaelsi | — |
| `gql` | DECISION: mediate inside AGNTCY's agentbridge as a second AgentBridge mode? | closed | P2 | jdiaconu | — |
| `imz3` | Preserve literal SDK agent output when decoding its serialization wrapper | closed | P2 | Rafael Silva (rafaelsi) | — |
| `jfb9` | Prevent PostgreSQL probe timeouts from restarting a healthy local deployment | closed | P2 | Rafael Silva (rafaelsi) | — |
| `ky1` | Preserve final audit evidence after local veto, cancellation or teardown | closed | P2 | — | — |
| `n6yr` | NOA demo bootstrap registers the MAS agents in the CFN | closed | P2 | — | — |
| `napb` | Stabilize the Docker Compose adapter profile test on slow runners | closed | P2 | Rafael Silva (rafaelsi) | — |
| `nqbn` | Investigate live polling on dashboard and audit lists | closed | P2 | Rafael Silva (rafaelsi) | — |
| `p6g` | DISAGREEMENT: is the interceptor SDK a data path or a product? | closed | P2 | — | — |
| `qljy` | Investigate intermittent native Envoy activation rejection during live Minikube qualification | closed | P2 | Rafael Silva (rafaelsi) | — |
| `rgv5` | Preserve SHADi authorization audit when activation expires after CF allow | closed | P2 | Rafael Silva (rafaelsi) | — |
| `s9lx` | Align NOA UI planner and conversation card heights | closed | P2 | Rafael Silva (rafaelsi) | — |
| `slj` | Settle the route table's item_kind vocabulary and correct the sample | closed | P2 | Rafael Silva (rafaelsi) | — |
| `sm8v.10` | Complete the qualified adapter release image bundle | closed | P2 | copasseron | — |
| `sm8v.11` | Prevent stale main reruns from moving latest image tags | closed | P2 | copasseron | — |
| `sm8v.12` | Require CLI packaging checks on merge queue trees | closed | P2 | copasseron | — |
| `sm8v.13` | Include the Apache license in Helm archives | closed | P2 | copasseron | — |
| `sm8v.5` | Validate OpenShell ownership on the actual mutation base | closed | P2 | copasseron | — |
| `sm8v.6` | Fence retirement deletes with UID and resource version | closed | P2 | copasseron | — |
| `sm8v.7` | Reject OpenShell Service port drift before routing | closed | P2 | copasseron | — |
| `sm8v.8` | Require managed Kubernetes platform environment before changes | closed | P2 | copasseron | — |
| `sm8v.9` | Require custom Kubernetes retirement targets before install | closed | P2 | copasseron | — |
| `t5u` | RISK: production SLIM identity, steering and bypass controls need qualification | closed | P2 | copasseron | — |
| `t9w` | Allow filtering audit records with unspecified returned disposition | closed | P2 | — | — |
| `v77` | Fix Envoy journal healthcheck panic | closed | P2 | — | — |
| `x8v` | Supervisor explicit-denial decision superseded by OpenShell | closed | P2 | — | — |
| `ypu` | Do not mark Envoy local reset or timeout replies as completed upstream responses | closed | P2 | — | — |
| `z1x` | Honor cancellation and release native resources in local A2A compatibility server | closed | P2 | — | — |
| `zfx1` | Keep optional Go cache export from blocking CI builds | closed | P2 | rafaelsi | — |
| `zx55` | Align CLI dry-run flags with supported plan actions | closed | P2 | — | — |
| `11l` | RISK: Beads hooks are not installed consistently across clones | closed | P3 | rafaelsi | — |
| `60tu` | Investigate intermittent parallel frontend E2E worker shutdown | closed | P3 | rafaelsi | — |
| `are` | [Discussion] Use cases / demos of integration | closed | P3 | jdiaconu | — |
| `ezb` | [Discussion] Consuming fabric collective context for enforcement | closed | P3 | — | — |
| `jyjt` | Investigate first UI API timeout after published SHADi Helm rollout | closed | P3 | — | — |
| `our` | RISK: missing repository quality-gate CI | closed | P3 | rafaelsi | — |
| `qj3` | docs/README.md says architecture.md describes 'the three bands'; architecture.md says 'Two bands' | closed | P3 | jdiaconu | — |
| `w6v8` | Minikube sample application does not implement the documented tools echo endpoint | closed | P3 | Rafael Silva (rafaelsi) | — |
