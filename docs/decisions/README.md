# Decisions (ADRs)

Tracked architecture decisions — the "why" behind the project's direction. Each decision is
a short, numbered Markdown file (a lightweight ADR). Superseding decisions reference the
ones they replace rather than editing history.

## How decisions are tracked

- One file per decision, numbered `NNNN-title.md`, with **Status**, **Context**,
  **Decision**, and **Consequences**.
- Active work and the discussion trail live in **Beads** (`bd`); an accepted decision is
  distilled here.
- Topics still **under discussion** live in [`open-questions.md`](open-questions.md) and are
  tracked as Beads issues labeled `discussion` until resolved into an ADR.

## Index

| # | Decision | Status |
|---|----------|--------|
| [0001](0001-l7-envoy-sole-enforcement-point.md) | L7 Envoy filter/proxy is the sole allow/block decision point | Accepted |
| [0002](0002-ebpf-and-wasm-are-correlation-only.md) | eBPF and Wasm are correlation-only, not enforcement | Accepted |
| [0003](0003-traceparent-propagation-in-scope.md) | W3C `traceparent` propagation is in scope | Accepted |
| [0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md) | The Cognition Engine is an out-of-process gRPC service | Accepted |
| [0005](0005-enforcement-node-of-the-ioc-cognition-fabric.md) | The proxy is the Enforcement node of the IoC Cognition Fabric (L9 + OXP core) | Accepted |
| [0006](0006-initial-project-structure.md) | Initial project structure mirrors the legacy layout as a README-first skeleton | Accepted |
