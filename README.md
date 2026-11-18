# ioc-scaling-enforcement-proxy

The Enforcement node of the IoC Cognition Fabric: hold an in-scope interaction, ask CF for a
`Disposition`, apply it and record the result. CF owns policy and CE orchestration.

## Setup CLI

The generic [setup CLI and Python API](cli/README.md) configure your MAS with
Envoy, SHADi or OpenShell on Compose or Kubernetes, using published images and
bundled deployment resources. No external source checkout is required. Supply
your native MAS files or deployed workloads and identities/registration inputs;
optionally provision CF/OXP and a CE.

Run `make cli-install`, then `cli/.venv/bin/ioc-scaling init`. Inspect with
`doctor` and `plan` before `up`. The [CLI guide](cli/README.md) lists adapter
prerequisites, local image use and lifecycle boundaries. Package and documentation
publication remain deferred.

## Current implementation

The OSS proxy has no frontend, database, BFF, settings API or local audit query service.
Adapters send audit records directly to CFN using its published append contract and validate
committed receipts. A bounded volatile queue retries transient failures without blocking enforcement;
full queues, permanent rejection and process restarts can lose evidence. See
[ADR 0047](docs/decisions/0047-cfn-only-audit-without-proxy-persistence.md).
The pinned CFN contract includes OpenShell middleware authorization and response-observation
variants. The proxy preserves their context and linking for direct append. Named native
campaigns verify local CFN persistence; release qualification remains separate (`hck.2`).
Production transport and release qualification remain open (`hck.1`, `vpf.2`).

- Go mediation core and Envoy Go HTTP filter for explicitly configured inbound/outbound routes.
- Published reference-only CF `GetDisposition` client; allow/block; fail-closed by default;
  explicit unsupported-action failure.
- Asynchronous, bounded in-memory delivery directly to CFN; best-effort delivery with drop and reachability metrics.
- CF-owned audit protobufs and committed receipt validation; no proxy-owned service schemas.
- Rust Proxy-Wasm traceparent extension, local Envoy composition, Go/container/Wasm CI.
- Scoped Istio A2A adoption through `ioc-operator`, with Kubernetes NOA Envoy and SHADi setups (see the demo validation evidence).
- Optional Envoy boundary-owned proposed-activity publication through OTLP before CF evaluation.
- Upstream SHADi sender hosts (postponed from the December release by ADR 0045): synchronous mTLS authorization, direct A2A/SLIM,
  linked reply observations. Experimental native MCP sender hosts separately authorize `tools/call`;
  no external receiver gate or governed LLM leg.

The local Compose runtime selects Envoy, SHADi or OpenShell through the shared controller;
CFN and its audit storage remain external. Start with the [runtime guide](deployments/README.md).

The replacement AgentBridge flavor is in `crates/ioc-shadi-verifier`,
`crates/ioc-shadi-host` and `backend/internal/adapters/shadi`. It pins unmodified
upstream SHADi and shares the existing Go core and direct CFN audit delivery with Envoy.
The host binary (`ioc-shadi-host`) is published as an image, see [deployments](deployments/README.md#shadi-host-image).
See the [sender contract](docs/specs/shadi-verifier.md).
The old Go relay was removed after [real CF/OXP demo qualification](demos/docker-compose/noa/README.md).
The [NOA demo](demos/docker-compose/noa/README.md) builds one upstream
`noa-trip-planner-a2a` MAS. Its UI calls the MAS directly; Envoy mediates 16
outbound A2A/MCP/LLM routes. Demo CE evaluates configured content rules using SDK events
and eligible OXP context; production semantic CE qualification remains pending.
Trusted sender hosts run separately from the generic authorization API profile.
Cilium and SDK remain targets. Main includes the
[NOA OpenShell profile](demos/docker-compose/noa/openshell/README.md), with native HTTP clients,
actual sandbox provisioning and the shared middleware/core/CFN delivery. Named local real CF/OXP runs
cover the documented topology; production, full switching and release/SLO qualification remain separate. The optional Envoy boundary publisher exports
selected proposed activities through Collector/OXP; the separate CF tracing RPC remains deferred. HTTP route mediation does not imply L9 classification, opaque HTTPS
visibility or non-bypassability.

The [Example MAS developer guide](demos/docker-compose/example-mas/README.md) provides
an independent two-agent/MCP application with the real Observe SDK. It demonstrates
a complete CFN/OXP/demo-ce stack, canonical identity input, and automatic Envoy,
SHADi and OpenShell setup. Its guide distinguishes tests from live qualification.

## Technical direction

One Go core, transport adapters and CF-owned decisions. CFN owns production audit persistence;
each adapter delivers evidence directly to CFN. Kubernetes/Envoy
remains the primary production target. Modify/inject and full tracing are deferred.
[Accepted ADR 0045](docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) sets December 15, 2026 to Sidecar
(Kubernetes/Envoy through explicit manifests), an OpenShell supervisor-middleware adapter and AgentBridge
A2A/MCP over HTTP/1.x on OpenShell; SHADi follows in a later release. The experimental OpenShell
adapter and Docker planner are implemented, with scoped local real CF/OXP evidence. Scoped Istio adoption is additionally implemented through
the proxy chart's [optional operator](deployments/helm/ioc-enforcement-proxy/operator.md);
the proxy-owned supervisor is replaced by OpenShell. The published CF
request remains reference-only under [ADR 0036](docs/decisions/0036-cfn-enforcement-contract-v1.md);
see the [ADR index](docs/decisions/README.md).
ADR 0041 changes AgentBridge to sender authorization and retires the old native MCP relay.
The current [native MCP sender experiment](crates/ioc-slim-mcp-host/README.md) uses a
separately pinned transport extension. Envoy's release and qualification requirements remain intact.

A metadata-based integration demo is possible with the published API.

The third Docker selector is `make demo name=noa adapter=openshell infra=docker action=up|verify|down`.
It prepares an authenticated gateway and reuses the common CF/OXP stack from the existing `.env`
inputs. The UI defaults to `18090`; adapter switches retain shared data and platform services.
Coordinate startup/outage verification first. See the [pinned v0.1.6 contract](docs/specs/openshell-middleware.md)
and [Proposed LLM scope amendment](docs/decisions/0046-proposed-december-llm-http-coverage.md);
SHADi coverage and ADR 0045's accepted December exclusions are unchanged.

## Development

Install the shared deployment test dependencies in your Python environment before Python tests:

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install -r tests/requirements.txt
```

```sh
make build
make test
make docs-beads-check
make sidecar-build
make shadi-test
make shadi-integration  # real SLIM and CF contract test fixture
make dev action=config  # RUNTIME_ENV selects adapter, identity file and installation policy
```

`make build` builds the backend module; the actual Linux Envoy shared library requires the tagged
container build. `make test` covers the Go module plus Python command/CI checks. Live CF tests are opt-in. See the [Python suite guide](tests/README.md) to run tests by area. The [scripts guide](scripts/README.md) describes the separate E2E driver.

## Documentation

- [Architecture](docs/architecture.md): current components, boundaries and evidence baseline.
- [Charter](docs/charter.md): goals, commitments and KPI definitions.
- [Specifications](docs/specs/README.md): current behavior and explicit implementation gaps.
- [Proxy workflows](docs/specs/proxy-workflows.md): Mermaid sequences and a log-guided walkthrough of Envoy and SHADi.
- [Demo scenario](docs/demos/scenario_oct_20.md): integration versus semantic claims.
- [Status](docs/status.md), [actions](docs/actions.md), [roadmap](docs/roadmap.md): generated Beads views.
- [Documentation ownership](docs/README.md), [agent instructions](AGENTS.md), [TOME steering](.tome/wiki.md).

The Beads snapshot committed on `main` owns shared task state. Local Dolt is a disposable working
copy; use the [guarded synchronization workflow](docs/README.md#beads-synchronization).

## Contributing

See the [contributing guidelines](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).
Report security issues privately as described in [SECURITY.md](SECURITY.md).

## License

Licensed under the Apache License 2.0 — see [LICENSE](LICENSE.txt) for the full text.
