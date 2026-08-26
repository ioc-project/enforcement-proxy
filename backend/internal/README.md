# backend/internal/

Private packages (not importable outside this module). The bulk of the proxy's behavior.

> **Status:** mediation, audit persistence, standalone, filter boundary and read-only BFF packages
> are implemented. The L9/tool metadata provider is deliberately an extension point, not a parser.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `core` | Request classification, aggregator record pusher, and the request store. No CE chain or engine registry — that is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `filter` | Envoy Go filter adapter — **buffers** the mediated item (incl. A2A), submits it over `ioc.cf.enforcement.v1`, and applies the returned `Disposition`: `allow`, `block` — `modify` and `inject` are deferred, not dropped ([ADR 0013](../../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)); a disposition this build cannot apply must **fail explicitly**, never downgrade to `block`. |
| `standalone` | The plain HTTP reverse-proxy data plane used without Envoy. |
| `operator` | Kubernetes controllers for the MultiAgentSystem CRD; sidecar/EnvoyFilter/WasmPlugin injection. No CE service/chain CRDs ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `bff` | 3-tier backend-for-frontend (gRPC adapters → services → repositories) for Request/Metrics/Trace/Config. No CE-configuration surface — CE selection is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `models`, `config`, `pkg` | Domain types, the sidecar-spec YAML loader, and shared internal utilities. |
