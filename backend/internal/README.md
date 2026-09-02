# backend/internal/

Private packages (not importable outside this module). The bulk of the proxy's behavior.

> **Status:** request/audit persistence, the read-only BFF, CF client, mediation core and HTTP filter
> are implemented. Kubernetes-controller and other deployment-flavor packages remain target architecture.

Runtime composition is split: `ioc-proxy-controller` owns AuditRecord queries and the Envoy sidecar
owns the CF connection and direct audit writer. The legacy `standalone` and `operator` entries below
remain target architecture, not current commands.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `core` | Implemented audit record service/store abstractions and allow/block enforcement wrapper. No CE chain or engine registry — that is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `filter` | Envoy Go filter adapter — buffers explicitly configured HTTP requests, submits only the four `ioc.cf.enforcement.v1` references, and applies `allow` / `block`. L9, tool-call and A2A adapters remain future work; unsupported dispositions fail explicitly. |
| `standalone` | Target plain HTTP reverse-proxy data plane; no current package or command. |
| `agentbridge` *(target)* | The **AgentBridge** — the SLIM mediation adapter and **the default flavor** ([ADR 0023](../../docs/decisions/0023-the-agentbridge-is-the-default-flavor.md)). It is not implemented in this module. |
| `operator` | Target Kubernetes controllers for the MultiAgentSystem CRD and sidecar injection; no current package or command. No CE service/chain CRDs ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `bff` | Implemented read-only AuditRecord BFF (gRPC adapters → services → repository). No CE-configuration surface — CE selection is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `models`, `config`, `pkg` | Domain types, the sidecar-spec YAML loader, and shared internal utilities. |
