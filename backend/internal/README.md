# backend/internal/

Private packages (not importable outside this module). The bulk of the proxy's behavior.

> **Status:** request/audit persistence, the read-only BFF and a thin enforcement client service are
> implemented. The remaining packages below describe target architecture and are not present yet.

Runtime composition is outside this tree: `ioc-proxy-controller` owns AuditRecord queries. The thin CF
service is a reusable module until a mediating component owns its connection. The legacy `standalone`
and `operator` entries below are target data-plane/Kubernetes architecture, not current commands.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `core` | Implemented audit record service/store abstractions and allow/block enforcement wrapper. No CE chain or engine registry — that is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `filter` | The **Envoy filter adapter** (one of the three *named* mediation adapters — [ADR 0021](../../docs/decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md); five slots for six flavors, and eBPF has none) — **buffers** the mediated item (incl. A2A), submits it over `ioc.cf.enforcement.v1`, and applies the returned `Disposition`: `allow`, `block` — `modify` and `inject` are deferred, not dropped ([ADR 0013](../../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)); a disposition this build cannot apply must **fail explicitly**, never downgrade to `block`. |
| `standalone` | The plain HTTP reverse-proxy data plane used without Envoy; the **supervisor adapter** packages it as a container entrypoint. Language undecided (`-02j.3`). |
| `agentbridge` *(target)* | The **AgentBridge** — the SLIM mediation adapter and **the default flavor** ([ADR 0023](../../docs/decisions/0023-the-agentbridge-is-the-default-flavor.md)). Terminates SLIM sessions on both sides and relays; `block` is bus-native non-delivery with an explicit signal, never silent. Optionally paired with the **containment layer** ([ADR 0022](../../docs/decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). Where it lives is gated on the runtime choice (`-02j.3`). |
| `operator` | Kubernetes controllers for the MultiAgentSystem CRD; sidecar/EnvoyFilter/WasmPlugin injection. No CE service/chain CRDs ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `bff` | Implemented read-only AuditRecord BFF (gRPC adapters → services → repository). No CE-configuration surface — CE selection is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `models`, `config`, `pkg` | Domain types, the sidecar-spec YAML loader, and shared internal utilities. |
