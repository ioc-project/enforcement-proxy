# backend/internal/

Private packages (not importable outside this module). The bulk of the proxy's behavior.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `core` | Cognition Engine chain, engine registry, request classification, aggregator record pusher, and the request store. |
| `filter` | Envoy Go filter adapter — evaluates requests/responses (incl. A2A) and applies the allow/block decision. |
| `standalone` | The plain HTTP reverse-proxy data plane used without Envoy. |
| `operator` | Kubernetes controllers for the CE service/chain and MultiAgentSystem CRDs; sidecar/EnvoyFilter/WasmPlugin injection. |
| `bff` | 3-tier backend-for-frontend (gRPC adapters → services → repositories) for Request/Metrics/Trace/Config/Cognition. |
| `models`, `config`, `pkg` | Domain types, the sidecar-spec YAML loader, and shared internal utilities. |
