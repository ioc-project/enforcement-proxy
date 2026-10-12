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
  internal gRPC append/read and read-only HTTP BFF.
- `internal/auditmtls`: certificate identity and authorized journal writers.

The unused earlier `core/enforcement` wrapper was removed. `core/mediation` owns the runtime
decision lifecycle; `pkg/cfenforcement` owns the CF wire client and metadata registry.

## Package layout and dependencies

```text
internal/
  shadiverifier/         authenticated sender authorization and observations
  envoy/                 HTTP adapter, route selection and peer binding
  runtimeconfig/         shared runtime settings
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

The Envoy filter owns the CF client and journal connection. The mediation-core owns the database.
Journal mTLS is default; local plaintext requires explicit paired flags. The bounded volatile
queue can drop any record, including a block record. Nothing emits content/traces into CF ingestion.

The AgentBridge runtime profile hosts the authorization API; sender hosts use the reusable
Rust crates outside this directory. Supervisor and Kubernetes operator remain targets.
Go owns shared enforcement and Envoy; Rust owns the SHADi host/verifier and the
traceparent extension under `wasm/` (ADR 0039 amends ADR 0030 for AgentBridge).
The proxy ships no eBPF loader. See [architecture](../docs/architecture.md).

## Build and run

Use root `make build` for the mediation-core and ordinary Go packages, and `make test` for all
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
