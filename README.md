# ioc-scaling-enforcement-proxy

The Enforcement node of the IoC Cognition Fabric: hold an in-scope interaction, ask CF for a
`Disposition`, apply it and record the result. CF owns policy and CE orchestration.

## Current implementation

- Go mediation core and Envoy Go HTTP filter for explicitly configured inbound/outbound routes.
- Published reference-only CF `GetDisposition` client; allow/block; fail-closed by default;
  explicit unsupported-action failure.
- Asynchronous, bounded in-memory journal to the mediation-core; best-effort delivery with drop metrics.
- `ioc-mediation-core` owns the PostgreSQL audit store, internal gRPC append/read and read-only HTTP BFF.
- React explorer over the mediation core BFF, including persisted-record metrics, audit table/detail and 404.
- Rust Proxy-Wasm traceparent extension, local Envoy composition, Go/container/Wasm CI.
- Upstream SHADi sender hosts: synchronous mTLS authorization, direct A2A/SLIM,
  linked reply observations. No external receiver gate or governed MCP/LLM leg.

The local Compose runtime selects either the SHADi authorization API or Envoy with its Go/Wasm installers
and HTTP test upstream; PostgreSQL, the mediation-core and the explorer UI are shared. CF remains external. Start with the [runtime guide](deployments/README.md).

The replacement AgentBridge flavor is in `crates/ioc-shadi-verifier`,
`crates/ioc-shadi-host` and `backend/internal/shadiverifier`. It pins unmodified
upstream SHADi and shares the existing Go core, journal and mediation-core with Envoy.
See the [sender contract](docs/specs/shadi-verifier.md) and
[Financial demo](demos/docker-compose/financial-assistant/README.md).
Use `ADAPTER=shadi make demo name=financial-assistant action=up` or `ADAPTER=envoy make demo name=financial-assistant action=up`
to showcase the same Financial Assistant with either adapter. Switching retains
the shared backend and audit history; repeat the selection for `action=verify`.
The old Go relay was removed after [real CF/OXP demo qualification](demos/shared/README.md).
The [NOA demo](demos/docker-compose/noa/README.md) builds one upstream
`noa-trip-planner-a2a` MAS. Its UI calls the MAS directly; Envoy mediates 16
outbound A2A/MCP/LLM routes. Evaluation by content remains pending.
Trusted sender hosts run separately from the generic authorization API profile.
Supervisor, operator/injection, Cilium and SDK remain targets. No proxy emits content
or traces to CF ingestion. HTTP route mediation does not imply L9 classification, opaque HTTPS
visibility or non-bypassability.

## Technical direction

One Go core, transport adapters, CF-owned decisions, mediation-core-owned evidence. AgentBridge is the
lead flavor; Kubernetes/Envoy remains the primary production target. Modify/inject and full tracing
are deferred. Accepted ADR 0035 limits December 15, 2026 to AgentBridge and Kubernetes/Envoy
through explicit manifests; supervisor and automatic injection are deferred. The CF content-input
contract remains proposed in ADR 0033; see the [ADR index](docs/decisions/README.md).
ADR 0041 changes only AgentBridge to sender authorization and removes native-MCP
coverage from that flavor. Envoy's release and qualification requirements remain intact.

A metadata-based integration demo is possible with the published API. Content-aware enforcement
still needs agreement on how CF receives and identifies the exact held item before deciding.

## Development

Install the declarative Envoy parser in your Python environment before Python tests:

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install -r demos/shared/envoy/requirements.txt
```

```sh
make build
make test
make docs-beads-check
make sidecar-build
make shadi-test
make shadi-integration  # real SLIM/mediation-core/Postgres, CF contract test fixture
make dev adapter=envoy action=config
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
