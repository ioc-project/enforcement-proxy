# Hackathon Entries

Two entries under **IoC theme 2 — "cognition-level guardrails"**, both on the **Hackathon track**
(idea + working demo), tracked in Beads under the `hackathon` label.

| # | Idea | What it shows | Beads epic |
|---|------|---------------|-----------|
| 1 | **Cognition Firewall** | Live cognition-level guardrails on a MAS through the Enforcement Proxy, with a real-time decision dashboard. | `ioc-scaling-enforcement-proxy-58t` |
| 2 | **Cognition SDK** | Sidecar-less, kernel-less enforcement: an in-process SDK replacing the eBPF + Envoy-filter data path. | *graduated* → `ioc-scaling-enforcement-proxy-ifh` |

They compose: idea 2's SDK is a different data path to the same guardrail and observability that
idea 1 visualizes, so a live comparison of the two is itself a compelling demo.

**Note on idea 2.** Its hackathon epic `j3c` has been **superseded** by the P1 roadmap epic
[`Interceptor SDK data path`](roadmap.md) (`ioc-scaling-enforcement-proxy-ifh`), and its six child
tasks were reparented there. The SDK is no longer an exploration — it is a supported dev/test data
path and the project's adoption accelerator. See
[ADR 0007](decisions/0007-deployment-flavors.md).

Epic `58t` also now carries **milestone M8**, the December end-to-end prototype and demo, so the
Cognition Firewall demo is the vehicle for the roadmap's headline deliverable rather than a
side project.

---

## Idea 1 — Cognition Firewall

**Cognition-level guardrails for multi-agent systems, live.**

- **IoC angle:** theme 2's named *"cognition-level guardrails"*, built on the Enforcement Proxy — the
  Enforcement node of the Cognition Fabric.
- **Tracked in Beads:** epic `58t` (label `hackathon`) plus child tasks `58t.1`–`58t.6`, and `58t.7`
  for the December milestone.

### The pitch

Multi-agent systems increasingly coordinate across agents, LLMs, and MCP servers on a shared intent —
but there is no trustworthy place to *see* that coordination and *change the outcome* of an action
that is misaligned, unsafe, or off-intent before it takes effect. **Cognition Firewall** is a live
demo of exactly that: a small MAS runs through the Enforcement Proxy, a Cognition Engine guardrail
judges each action against the shared intent, and a real-time dashboard shows **what the fabric
allowed, what it changed, and what it blocked — and why.**

### What the audience sees

1. A small MAS pursues a **shared intent** (e.g. "book this trip within policy", or "triage this
   incident without touching prod data"). Agents talk to each other, an LLM, and an MCP tool.
2. The **dashboard** lights up in real time: the agent graph, the shared intent, and each mediated
   hop, correlated by `traceparent`.
3. Normal coordination flows through — **allowed**, and visibly correlated end-to-end.
4. An agent attempts a **misaligned or unsafe action**. The guardrail returns a `Disposition` and the
   proxy applies it: **blocked**, with a plain-language reason on the dashboard.
5. A second attempt is **amended** rather than blocked — the dashboard shows the submitted form
   alongside the applied form, which is what makes an amendment auditable.
6. Takeaway: alignment and governance enforced at the MAS communication boundary, observable and
   auditable — the Cognition Fabric's Enforcement node in miniature.

### What we build

Deliberately self-contained — **no full Kubernetes / Envoy / operator stack** for the hackathon
slice. Each item is a Beads task under `58t`.

| # | Slice | Beads | Notes |
|---|-------|-------|-------|
| 1 | Demo MAS scenario | `58t.1` | Scripted and deterministic; shared intent + ≥1 intentional violation. |
| 2 | Minimal mediation data path | `58t.2` | Standalone reverse-proxy mode: mediate agent→LLM / →MCP / →agent, `traceparent` correlation, apply a `Disposition`. |
| 3 | Cognition Engine guardrail | `58t.3` | `ioc.ce.v1` `Evaluate` / `GetInfo`; L9-flavored alignment/safety policy, optionally LLM-judged with a deterministic fallback. |
| 4 | Cognition Firewall dashboard | `58t.4` | Single-page mini-OXP: MAS graph, shared intent, per-hop disposition + reason, submitted vs applied form, live updates. |
| 5 | Demo script & narrative | `58t.5` | 3–5 minute runnable walkthrough plus talking points. |
| 6 | Pitch one-pager / PRFAQ | `58t.6` | Optional supporting material for judging. |
| 7 | **M8 — full Kubernetes prototype + demo** | `58t.7` | The December milestone: the same story on a real cluster with sidecar injection and OXP. |

Build order comes from `bd ready`: `58t.1` and `58t.2` are unblocked; `58t.3` and `58t.4` build on the
data path; `58t.5` depends on all four; `58t.7` depends on the M4, M3 and M6 milestones.

### How it maps to IoC

| IoC concept | In the demo |
|-------------|-------------|
| **Enforcement** (Cognition Fabric node) | the proxy that mediates and applies the disposition |
| **Enforcing CF APIs** | the tier the proxy submits to and receives a `Disposition` from |
| **L9** | the guardrail judges each action against the shared intent |
| **OXP** | the real-time dashboard of hops, dispositions, and reasons |
| **Cognition Engine** | the `ioc.ce.v1` service returning the decision + reason |
| **Trace correlation** | `traceparent` ties the MAS conversation together end-to-end |

---

## Idea 2 — Cognition SDK (now the Interceptor SDK data path)

**Replace the eBPF + Envoy-filter data path with an in-process SDK.**

- **IoC angle:** cognition-level guardrails delivered as a library the workload embeds — lowering the
  barrier to enforcement to a `pip install` and one line of code.
- **Tracked in Beads:** epic `ioc-scaling-enforcement-proxy-ifh` (P1), with tasks `j3c.1`–`j3c.6`
  reparented under it and `ifh.1` carrying milestone M6.

### The pitch

The cluster data path is powerful but heavy: **eBPF** for trace propagation, an **Envoy Go L7 filter**
for mediation, and a **Wasm** injector for `traceparent` — requiring Kubernetes, Istio/Envoy, and
privileged kernel access. Many teams just want guardrails on an agent running in a notebook, on a
laptop, or serverless. The **interceptor SDK** delivers the same three capabilities — trace
correlation, the `Disposition`, and cognitive observability — **entirely in-process**, with **zero
infrastructure**. Bonus: an in-process SDK sees the agent's real semantics (tool names, arguments,
intent), which is richer context for an L9 decision than a network boundary can offer.

### What the audience sees

1. An ordinary Python agent (LLM call + MCP tool call) — no Kubernetes, no Envoy, no eBPF.
2. `pip install` the SDK and wrap the agent in **one line** (a decorator or context manager).
3. Run it: `traceparent` correlation and the `Disposition` happen inline, and the same
   Cognition-Firewall-style dashboard lights up — driven purely by SDK-emitted events.
4. Trigger a misaligned action → the SDK **applies the disposition in-process** with a clear reason.
5. **Side-by-side:** the cluster stack vs. the SDK, with a when-to-use matrix.

### What we build

| # | Slice | Beads | Replaces |
|---|-------|-------|----------|
| 1 | SDK core: outbound-call interception + in-process `traceparent` | `j3c.1` | eBPF propagator + Wasm injector |
| 2 | Inline guardrail client + local disposition application | `j3c.2` | Envoy Go L7 filter |
| 3 | Cognitive-observability emit from the SDK | `j3c.3` | operator/aggregator scraping |
| 4 | One-line integration ergonomics + example agent | `j3c.4` | sidecar injection |
| 5 | Demo & comparison: SDK vs cluster stack | `j3c.5` | — |
| 6 | TypeScript/JS SDK parity (stretch) | `j3c.6` | — |
| — | **M6 — time to first enforcement under 30 min** | `ifh.1` | the adoption KPI |

### Trade-offs (honest framing)

| | Cluster flavors (sidecar+Envoy / eBPF / Cilium) | Interceptor SDK |
|-|-------------------------------|---------------|
| Infra | Kubernetes / Istio / Envoy; privileged eBPF | none — a library |
| Coverage | **transparent**, works on gray-box workloads | **cooperative** — the workload must adopt it |
| Context | boundary-level, enriched by OXP trajectories | **app-level** (tool names, args, intent) |
| Languages | language-agnostic at the boundary | one SDK **per language** |
| Best for | untrusted / unmodifiable / cross-vendor MAS | first-party agents, notebooks, demos, DP trials |

Conclusion: **complementary**, not a replacement. Because it is cooperative, the SDK cannot cover the
gray-box MAS IoC targets — but it makes cognition-level guardrails adoptable in minutes, which is why
it is the project's adoption accelerator. Settled in
[ADR 0007](decisions/0007-deployment-flavors.md); the open question of whether it is *also* a product
in its own right is tracked by `ioc-scaling-enforcement-proxy-p6g`.

---

## Why these are strong entries

Both make the charter tangible, hit theme 2's named "cognition-level guardrails", demo in minutes,
and — importantly — **every slice carries forward into the real epics**: the enforcement core, the
Enforcing CF API contract, OXP integration, CE integration, and the SDK data path. Nothing here is
throwaway. See [`glossary.md`](glossary.md) for terms and [`charter.md`](charter.md) for IoC
alignment.
