# ioc-scaling-enforcement-proxy

The **Enforcement node of the IoC Cognition Fabric** — the fabric's only in-path component. It
mediates all L9 conversations and tool calling in a multi-agent system (MAS), submits each message or
tool call to the **Enforcing Cognition Fabric APIs**, and applies the returned **`Disposition`**:
*allow*, *block*, *modify*, or *inject*.

The Enforcing tier of the fabric *"need[s] the enforcement proxy to be in-the-middle."* Without it,
governance engines like CASA and Detective Investigations can observe a MAS but never change what it
does. Read [`docs/charter.md`](docs/charter.md) for the full argument.

## Current status

**Pre-implementation.** The repository holds the high-level component structure (skeleton folders with
READMEs), the full [`docs/`](docs/README.md) set, and a Beads-backed roadmap. There is no proxy
implementation, API contract, test suite, or deployment manifest yet.

The dated commitment is a **working prototype and demo of end-to-end enforcement on a Kubernetes MAS
on 2026-12-15** — see [`docs/roadmap.md`](docs/roadmap.md).

## Architecture direction

- **Mediate, then apply.** The proxy sits in the path of L9 conversations and tool calling. For each
  item it submits to the Enforcing CF APIs and applies the `Disposition` — including **modify**
  (amend the item) and **inject** (add messages into an L9 interaction), not just block. The proxy is
  mechanism; a Cognition Engine decides.
- **Three API tiers, one of which needs us.** *Analytics* is read-only, *Active* can talk to the MAS
  but not change it, and **Enforcing** can block, modify, and inject — and is the only tier that
  requires an in-path component.
- **Kubernetes first, four flavors.** Sidecar + Envoy filter is the default, since most production MAS
  deployments run on Kubernetes. Also **eBPF**, a dedicated **Cilium** flavor, and an in-process
  **interceptor SDK** for development and testing — the adoption accelerator, because it reduces a
  first encounter with enforcement to an import. All four implement the same `Disposition` contract.
- **Two contracts, both with CF.** **Enforcement** (`ioc.ce.v1`) submits a mediated item and waits
  for a `Disposition`. **Tracing** (`ioc.cf.tracing.v1`) emits the correlated trace into **CF
  ingestion** and expects nothing back. The proxy does not talk to OXP — see
  [ADR 0009](docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
- **White-box and black-box.** White-box MAS are instrumented with an **OpenTelemetry-based SDK**.
  Black-box MAS are neither owned nor instrumented, so **the proxy propagates and emits traces
  itself** through eBPF or Envoy filters — enforcement from a deployment change alone. Black-box is
  the adoption story, not a fallback. Both models emit to CF ingestion.
- **Enforce, and consume signals.** The proxy reads the **trajectories** CF reconstructs from what it
  emitted, and **Cognition Store** findings, to enrich what it submits — rather than re-deriving
  context the fabric already holds.
- **Evidence.** One auditable record per mediated item, carrying the submitted form, the disposition,
  and the applied form — so any amendment is reconstructable.

## Repository layout

- `backend/`, `frontend/`, `wasm/`, `sdk/`, `deployments/`, `scripts/` — the main software components.
  Each has a README describing its intended role; all are structure-only today. Start with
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
