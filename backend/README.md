# backend/

Implemented Go data plane, CF client and mediation-core-owned audit service.

## Implemented components

- `internal/shadiverifier`, `cmd/ioc-shadi-verifier`: private mTLS sender authorization and linked reply ingestion.
- `internal/core/mediation`: transport-neutral decision, static failure posture and final evidence lifecycle.
- `internal/envoy`: HTTP filter lifecycle, route configuration and peer binding. `cmd/ioc-sidecar-core` owns the Envoy ABI/shared library and shares the single `backend/go.mod` module with the other commands.
- `pkg/cfenforcement`: CF's published reference-only API and metadata-key registry.
- `internal/runtimeconfig`: environment configuration shared by both enforcement flavors.
- `internal/auditjournal`: best-effort asynchronous journal client and bounded queue.
- `internal/auditcodec`: canonical protobuf mapping and validation shared by journal and BFF.
- `internal/core/request`, `internal/bff`, `cmd/ioc-mediation-core`: audit domain, PostgreSQL,
  internal gRPC append/read, HTTP audit queries and runtime settings API.
- `internal/auditmtls`: certificate identity and authorized journal writers.
- `internal/activity`: OTel SDK proposed-activity producer and bounded OTLP/HTTP export.
- `internal/operator`, `cmd/ioc-operator`: CASA workload adoption, protected profile
  validation, Istio composition and live proxy/journal qualification.
- `internal/settings`: boot/runtime audit-destination selection and lazy internal storage initialization.

The unused earlier `core/enforcement` wrapper was removed. `core/mediation` owns the runtime
decision lifecycle; `pkg/cfenforcement` owns the CF wire client and metadata registry.

## Package layout and dependencies

```text
internal/
  shadiverifier/         authenticated sender authorization and observations
  envoy/                 HTTP adapter, route selection and peer binding
  activity/              boundary proposed spans and OTLP export
  operator/              scoped CASA-to-Istio adoption and qualification
  runtimeconfig/         shared runtime settings
  settings/              audit-destination mode and storage lifecycle
  auditjournal/          asynchronous journal delivery
  auditcodec/            protobuf conversion and validation
  auditmtls/             journal client/server identity
  bff/grpc/              audit append/read transport and HTTP gateway backing
  core/mediation/        shared enforcement lifecycle
  core/request/          audit domain and repository interfaces
    postgres/            persistence implementation
```

The Go backend contains no SLIM bindings; trusted Rust hosts own that transport.
Envoy and the SHADi authorization adapter share
configuration, audit delivery and wire mapping without importing each other's adapters.
Keep tests beside the package they exercise and fixtures under its `testdata/` directory.
Public import paths under `pkg/` are preserved; generated code under `api/server/` stays generated.

## Runtime and targets

Envoy and the SHADi verifier own CF enforcement clients and journal connections. The mediation-core
selects the audit destination and owns PostgreSQL only for internal modes. The database, BFF and
Explorer are local debugging facilities; production targets CFN audit persistence with no proxy UI
or database. CFN delivery consumes the pinned CF-owned generated append client and acknowledges
committed storage through the existing bounded journal. See [audit persistence](../docs/specs/audit-persistence-settings.md).
Journal mTLS is default; local plaintext requires explicit paired flags. The bounded volatile
queue can drop any record, including a block record. Boundary routes freeze complete selected HTTP
input, publish a completed SDK span to the Collector, then submit that activity pair to CF.
External-reference routes retain application-owned publication. The proxy reads no OXP/store API
and implements no CF tracing emitter.

The AgentBridge runtime profile hosts the authorization API; sender hosts use the reusable
Rust crates outside this directory. The Kubernetes operator supports scoped Istio
adoption, with bounded local and [NOA demo qualification](../demos/mini-kube/noa/docs/validation.md).
Production qualification remains pending. Supervisor remains a target.
Go owns shared enforcement and Envoy; Rust owns the SHADi host/verifier and the
traceparent extension under `wasm/` (ADR 0039 amends ADR 0030 for AgentBridge).
NOA demos include a scoped namespace eBPF MCP ingress guard; there is no host tracing loader or propagator. See [architecture](../docs/architecture.md).

## Build and run

Use root `make build` for the mediation-core, operator and ordinary Go packages, and `make test` for all
untagged tests, including the sidecar command. All commands share `backend/go.mod` and
`backend/go.sum`; no Go workspace or nested module is needed.
The Linux Envoy ABI uses `make sidecar-build` with the
`envoy` build tag, cgo and `c-shared`; ordinary Go unit tests do not load the plugin into Envoy.
See [deployment guide](../deployments/README.md) for local Compose and external CF setup.

For the complete development runtime, use root `make dev adapter=shadi action=doctor`,
then `make dev adapter=shadi action=up` (or `adapter=envoy`). The selected adapter,
mediation-core, PostgreSQL and Explorer run in Docker; CF and trusted SHADi hosts remain external.
Use `action=status|logs|down` to inspect or stop it without deleting volumes, and
`build=false` to reuse existing images. This is separate from demos and their application stacks.
For native Go debugging, run `go run ./cmd/ioc-mediation-core` or
`go run ./cmd/ioc-shadi-verifier` from `backend/` with the required environment already exported.
Go does not load `.env` automatically; native DB addresses must point to reachable host ports,
not Compose DNS names, and verifier mTLS configuration is still required.

Build the authorization API with `make shadi-verifier-image` and validate it with
`make shadi-verifier-image-test`. Configure `backend/.env.sample` and read the
[deployment guide](../deployments/README.md).

Use the [optional operator guide](../deployments/helm/ioc-enforcement-proxy/operator.md) for adoption,
release bundles and qualification conditions. Use the [Kubernetes demo guide](../demos/mini-kube/noa/README.md)
for `make demo name=noa adapter=envoy infra=mini-kube` and its local-development exceptions.
