# ioc-scaling-enforcement-proxy

The Enforcement node of the IoC Cognition Fabric: hold an in-scope interaction, ask CF for a
`Disposition`, apply it and record the result. CF owns policy and CE orchestration.

## Current implementation

- Go mediation core and Envoy Go HTTP filter for explicitly configured inbound/outbound routes.
- Published reference-only CF `GetDisposition` client; allow/block; fail-closed by default;
  explicit unsupported-action failure.
- Asynchronous, bounded in-memory journal to the controller; best-effort delivery with drop metrics.
- Controller-owned PostgreSQL audit store, internal gRPC append/read, read-only HTTP BFF.
- React explorer over the controller BFF, including persisted-record metrics, audit table/detail and 404.
- Rust Proxy-Wasm traceparent extension, local Envoy composition, Go/container/Wasm CI.
- Experimental SHADi mTLS authorization adapter using the same core and controller.
  The [Financial Assistant](demos/financial-assistant/README.md) selects
  `ADAPTER=shadi` or `ADAPTER=envoy`; SHADi requires a pinned, unmerged fork.

The local Compose runtime selects either AgentBridge/SLIM or Envoy with its Go/Wasm installers
and HTTP test upstream; PostgreSQL, the controller and the explorer UI are shared. CF remains external. Start with the [runtime guide](deployments/README.md).

The reusable A2A/SLIMRPC and native MCP/SLIM AgentBridge entry point remains `backend/pkg/agentbridge`.
Its implementation is organized under `backend/internal/agentbridge/{a2a,mcp,slim}`;
`backend/cmd/ioc-agentbridge` runs it. See the [backend layout](backend/README.md) and the
[deployment guide](deployments/README.md) for build, configuration and limits, and the
[MCP profile](docs/specs/mcp-mediation.md) for supported methods and separate runtime evidence.
Supervisor, operator/injection, Cilium and SDK remain targets. No proxy emits content
or traces to CF ingestion. HTTP route mediation does not imply L9 classification, opaque HTTPS
visibility or non-bypassability.

## Technical direction

One Go core, transport adapters, CF-owned decisions, controller-owned evidence. AgentBridge is the
lead flavor; Kubernetes/Envoy remains the primary production target. Modify/inject and full tracing
are deferred. Accepted ADR 0035 limits December 15, 2026 to AgentBridge and Kubernetes/Envoy
through explicit manifests; supervisor and automatic injection are deferred. The CF content-input
contract remains proposed in ADR 0033; see the [ADR index](docs/decisions/README.md).

A metadata-based integration demo is possible with the published API. Content-aware enforcement
still needs agreement on how CF receives and identifies the exact held item before deciding.

## Development

```sh
make build
make test
make docs-beads-check
make sidecar-build
RUNTIME_FLAVOR=agentbridge make enforcement-proxy-runtime-config
```

`make build` builds the backend module; the actual Linux Envoy shared library requires the tagged
container build. `make test` covers both Go modules plus Python command/CI checks. Live CF and
PostgreSQL tests are opt-in. The [scripts guide](scripts/README.md) describes the separate E2E driver.

## Documentation

- [Architecture](docs/architecture.md): current components, boundaries and evidence baseline.
- [Charter](docs/charter.md): goals, commitments and KPI definitions.
- [Specifications](docs/specs/README.md): current behavior and explicit implementation gaps.
- [Demo scenario](docs/demos/scenario_oct_20.md): integration versus semantic claims.
- [Status](docs/status.md), [actions](docs/actions.md), [roadmap](docs/roadmap.md): generated Beads views.
- [Documentation ownership](docs/README.md), [agent instructions](AGENTS.md), [TOME steering](.tome/wiki.md).

Beads/Dolt owns task state. JSONL is its passive export, not a synchronization protocol.
