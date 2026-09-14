# ioc-scaling-enforcement-proxy

The **Enforcement node of the IoC Cognition Fabric** — the fabric's only in-path component. Its
target architecture mediates L9 conversations and tool calling in a multi-agent system (MAS), submits
each message or tool call to the **Enforcing Cognition Fabric APIs**, and applies the returned **`Disposition`**.
*allow* and *block* are the initial delivery; *modify* and *inject* remain the target architecture but
are **deferred, not dropped**
([ADR 0013](docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)).

The Enforcing tier of the fabric *"need[s] the enforcement proxy to be in-the-middle."* Without it,
governance engines like CASA and Detective Investigations can observe a MAS but never change what it
does. Read [`docs/charter.md`](docs/charter.md) for the full argument.

## Current status

**Initial client, audit and HTTP mediation foundation.** The runnable implementation includes a
proxy-owned `AuditRecord` API with controller-owned PostgreSQL persistence, an internal gRPC journal
append RPC, and a read-only HTTP BFF, reusable Go modules
that call CF's published Enforcement API, and the `ioc_sidecar_core.so` Envoy Go filter. The filter
mediates explicitly configured inbound or outbound HTTP paths and applies reference-only `allow` /
`block` decisions. It does not emit tracing, provide Kubernetes injection, or claim L9/tool-call
classification.

The dated commitment is a **working prototype and demo of end-to-end enforcement on a Kubernetes MAS
on 2026-12-15** — see [`docs/roadmap.md`](docs/roadmap.md).

## Current local services

- `ioc-proxy-controller` owns the audit schema and append RPC on gRPC `:8081`; its HTTP gateway on
  `:8082` is read-only.
- `pkg/cfenforcement` and `core/enforcement` are reusable CF client/service modules. The Envoy
  sidecar owns their runtime configuration and connection.
- `ioc-sidecar-core` is the Envoy shared-library data plane. It is built as an installer image but
  is not started by Compose; workload injection is a separate concern.
- The Compose foundation starts only PostgreSQL and the audit BFF. CF remains external.

## Architecture direction

- **Mediate, then apply.** The proxy sits in the path of L9 conversations and tool calling. For each
  item it submits to the Enforcing CF APIs and applies the `Disposition`. The target architecture is
  wider than a gate — **modify** (amend the item) and **inject** (add messages into an L9 interaction)
  are first-class in it — but the initial delivery is `allow` and `block`, and a build that receives a
  disposition it does not implement must fail explicitly rather than downgrade
  ([ADR 0013](docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)). The proxy is
  mechanism; a Cognition Engine decides — and **CF, not the proxy, calls the CEs**
  ([ADR 0015](docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).
- **Two outbound fabric contracts, both with CF — and no third.** **Enforcement** (`ioc.cf.enforcement.v1`) submits a mediated
  item and waits for a `Disposition`. **Tracing** (`ioc.cf.tracing.v1`) emits the correlated trace
  into **CF ingestion** and gets back only an `IngestAck`. **December carries only the first of the
  two:** tracing is unscheduled since
  [ADR 0024](docs/decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md), so the
  prototype's evidence is the **audit record** alone. `ioc.cf.tracing.v1` stays architecture of record
  with no date, and `trace_id` survives in the Enforcement request as the join key — emission left,
  correlation identity did not. Both are outbound; the proxy has no
  inbound **fabric** contract and no fabric read path. Its current internal gRPC boundaries are
  proxy-owned, not fabric contracts. It does not talk to OXP — see
  [ADR 0009](docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
- **Six flavors; the AgentBridge leads.** The **AgentBridge** is the default flavor and December's
  lead deliverable ([ADR 0023](docs/decisions/0023-the-agentbridge-is-the-default-flavor.md)) — the
  only one not on HTTP: SLIM encrypts payloads end-to-end with MLS, so mediating it means *being* a
  SLIM endpoint rather than intercepting one
  ([ADR 0010](docs/decisions/0010-slim-mediation-endpoint-flavor.md)). It may optionally run beside a
  **containment layer** — a kernel-enforced egress allow-list that **contains but does not mediate**
  ([ADR 0022](docs/decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)), and that
  option is **verified optional**: a first-class SLIM app mediates with SLIM alone
  ([ADR 0025](docs/decisions/0025-the-agentbridge-mediates-with-slim-alone.md)). The AgentBridge has
  **two mediation modes** — the **relay** above, which is December's, and a **Hosted AgentBridge** that
  mediates in-process inside AGNTCY's `agentbridge` above MLS, after December and gated on AGNTCY
  ([ADR 0026](docs/decisions/0026-the-agentbridge-has-two-mediation-modes.md)). A mode, not a seventh
  flavor.
  **Kubernetes remains the primary production substrate**, served by the **sidecar + Envoy filter** at
  the lowest adoption cost of any flavor. Also a **container supervisor** that runs as PID 1 inside the
  agent's container for MAS deployed without Kubernetes, a dedicated **Cilium** flavor, **eBPF**, and
  an in-process **interceptor SDK** for development and testing — the adoption accelerator, because it
  reduces a first encounter with enforcement to an import. All six implement the same `Disposition`
  contract. Traffic reaches the proxy **transparently or by delegation**; transparent is what
  black-box MAS requires.
- **One core, three adapters.** The **mediation adapter** is the only per-flavor component
  ([ADR 0021](docs/decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)): it
  terminates how traffic arrives and expresses `block` in the local transport, and everything beneath
  it — the mediation core, both CF clients, the evidence writer — is one shared implementation. The
  three **named** ones are the AgentBridge, the Envoy filter adapter, and the supervisor adapter.
  Read the count precisely: there are **five adapter slots for six flavors** — Cilium's and the SDK's
  are deferred and unnamed, and **eBPF has none**, because there is no established way for host-level
  eBPF alone to apply a `Disposition` and since ADR 0018 the proxy only *consumes* eBPF signal
  ([`docs/architecture.md`](docs/architecture.md#six-flavors-five-adapter-slots--and-the-arithmetic-is-deliberate)).
- **One tier of three needs us.** *Analytics* is read-only and *Active* can talk to the MAS but not
  change it; **Enforcing** can block, modify, and inject, and is the only tier requiring an in-path
  component. That is the whole reason this project exists — the other two are not ours to build.
- **White-box and black-box.** *The December prototype cannot show the difference between these two:
  they differ only in who produces the trace, and tracing is unscheduled
  ([ADR 0024](docs/decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)).
  Black-box **mediation** ships and is the adoption argument; black-box **tracing** does not.*
  White-box MAS are instrumented with an **OpenTelemetry-based SDK**.
  Black-box MAS are neither owned nor instrumented, so **the proxy propagates and emits traces
  itself** through eBPF or Envoy filters — enforcement from a deployment change alone. Black-box is
  the adoption story, not a fallback. Both models emit to CF ingestion.
- **Enforce; don't reach back into the fabric.** CF owns ingestion, trajectories, and decisions. The
  **Cognition Engines** consume the trajectories CF reconstructs and `Publish` / `Retrieve-Notify` on
  the **Cognition Store**; CF attaches trajectory context to the submitted item before a CE sees it.
  The proxy submits what it mediated and emits what it applied — which keeps it thin and keeps
  fabric-lookup latency off a live agent conversation.
- **Evidence.** One auditable record per mediated item, carrying the submitted form, the disposition,
  and the applied form — so any amendment is reconstructable, and a block proves the upstream was
  never called.

## Repository layout

- `backend/`, `frontend/`, `wasm/`, `sdk/` (the interceptor SDK data path), `deployments/` (including
  the AgentBridge's deployment and SLIM control-plane configuration, the Cilium flavor and the
  container-supervisor images), `scripts/` — the main software components.
  Their READMEs preserve the target architecture. **Implemented today:** `backend/` (the Go module,
  the audit BFF, the CF client), `deployments/` (a working Compose file and Dockerfile — but **not**
  the Helm charts, and **not** the host eBPF propagator DaemonSet, which ADR 0018 retired), and
  `wasm/` (the Rust Proxy-Wasm traceparent injector), and `scripts/` (docs/Beads automation and the
  buf codegen wrapper). **Structure-only today:** `frontend/`, `sdk/`, and `backend/bpf/` — whose README describes a privileged eBPF loader
  the project has since decided not to ship. Start with
  [`backend/README.md`](backend/README.md).
- [`docs/`](docs/README.md) — charter, architecture, roadmap, specs, decisions, and the rest of the
  required template set.
- The roadmap lives in Beads; the narrative is [`docs/roadmap.md`](docs/roadmap.md).

## Project guides

- [`docs/charter.md`](docs/charter.md) — the problem, why now, scope, goals, and KPIs. **Start here.**
- [`docs/architecture.md`](docs/architecture.md) — the architecture of record.
- [`docs/glossary.md`](docs/glossary.md) — start here if a term is unfamiliar.
- [`.tome/wiki.md`](.tome/wiki.md) — ingest steering for the TOME agent.
- [`AGENTS.md`](AGENTS.md) and [`CLAUDE.md`](CLAUDE.md) — contributor and agent workflow.
- Task tracking uses Beads. In an initialized workspace, run `bd prime`, then `bd ready` to find work.
