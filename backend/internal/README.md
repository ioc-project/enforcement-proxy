# backend/internal/

Private packages (not importable outside this module). The bulk of the proxy's behavior.

> **Status:** request/audit persistence, the HTTP-read-only BFF with an internal append RPC, and a thin enforcement client service are
> implemented. The remaining packages below describe target architecture and are not present yet.

Runtime composition is outside this tree: `ioc-proxy-controller` owns AuditRecord queries. The thin CF
service is a reusable module until a mediating component owns its connection. The legacy `standalone`
and `operator` entries below are target data-plane/Kubernetes architecture, not current commands.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `core` | Implemented audit record service/store abstractions and allow/block enforcement wrapper. No CE chain or engine registry — that is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `filter` | The **Envoy filter adapter** (one of the three *named* mediation adapters — [ADR 0021](../../docs/decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md); five slots for six flavors, and eBPF has none) — **buffers** the mediated item (incl. A2A), submits it over `ioc.cf.enforcement.v1`, and applies the returned `Disposition`: `allow`, `block` — `modify` and `inject` are deferred, not dropped ([ADR 0013](../../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)); a disposition this build cannot apply must **fail explicitly**, never downgrade to `block`. It is a Go Envoy HTTP filter; Rust may provide an Envoy-hosted `traceparent` extension but is not the mediation host ([ADR 0030](../../docs/decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)). |
| `standalone` | The plain HTTP reverse-proxy data plane used without Envoy; the **supervisor adapter** packages the same Go mediation core as a container entrypoint. Its `block` form is still unspecified (`-x8v`). |
| `agentbridge` *(target)* | The **AgentBridge** — the SLIM mediation adapter and **the default flavor** ([ADR 0023](../../docs/decisions/0023-the-agentbridge-is-the-default-flavor.md)). It terminates SLIM sessions on both sides and relays; `block` is bus-native non-delivery with an explicit signal, never silent. It uses Go and the SLIM bindings when implemented ([ADR 0030](../../docs/decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)). |
| `operator` | Kubernetes controllers for the MultiAgentSystem CRD; sidecar/EnvoyFilter/WasmPlugin injection. No CE service/chain CRDs ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `bff` | Implemented AuditRecord BFF (gRPC adapters → services → repository): HTTP is read-only and internal gRPC accepts final journal appends. No CE-configuration surface — CE selection is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `models`, `config`, `pkg` | Domain types, the sidecar-spec YAML loader, and shared internal utilities. |
