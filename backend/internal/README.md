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
| `filter` | The **Envoy filter adapter** (one of the three *named* mediation adapters — [ADR 0021](../../docs/decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md); five slots for six flavors, and eBPF has none) — **buffers** the mediated item (incl. A2A), submits it over `ioc.cf.enforcement.v1`, and applies the returned `Disposition`: `allow`, `block` — `modify` and `inject` are deferred, not dropped ([ADR 0013](../../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)); a disposition this build cannot apply must **fail explicitly**, never downgrade to `block`. **Rust since [ADR 0028](../../docs/decisions/0028-rust-is-the-data-plane-language.md) (2026-09-07), and this is the decision's one open question:** the Go binding to Envoy's HTTP filter ABI is **superseded**, and which Rust host replaces it — `proxy-wasm` (sandboxed, constrained I/O, doubtful for a *blocking* submit), an Envoy dynamic module, or a native extension — is **not established**. It lands on the primary production substrate, so `-8pu` stays open on it. |
| `standalone` | The plain HTTP reverse-proxy data plane used without Envoy; the **supervisor adapter** packages it as a container entrypoint. **Rust, and therefore not a package in this Go tree** — [ADR 0028](../../docs/decisions/0028-rust-is-the-data-plane-language.md), 2026-09-07. *Read "Language undecided (`-02j.3`)" until then.* Its `block` form is still unspecified (`-x8v`). |
| `agentbridge` *(target)* | The **AgentBridge** — the SLIM mediation adapter and **the default flavor** ([ADR 0023](../../docs/decisions/0023-the-agentbridge-is-the-default-flavor.md)). Terminates SLIM sessions on both sides and relays; `block` is bus-native non-delivery with an explicit signal, never silent. Optionally paired with the **containment layer** ([ADR 0022](../../docs/decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)), which is now hosted **in-process** since it is a Rust library too. **Native Rust, and therefore not a package in this Go tree** — [ADR 0027](../../docs/decisions/0027-the-agentbridge-runs-natively-in-rust.md), 2026-09-07. *Read "Where it lives is gated on the runtime choice (`-02j.3`)" until then.* |
| `operator` | Kubernetes controllers for the MultiAgentSystem CRD; sidecar/EnvoyFilter/WasmPlugin injection. No CE service/chain CRDs ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `bff` | Implemented AuditRecord BFF (gRPC adapters → services → repository): HTTP is read-only and internal gRPC accepts final journal appends. No CE-configuration surface — CE selection is CF's ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `models`, `config`, `pkg` | Domain types, the sidecar-spec YAML loader, and shared internal utilities. |
