# backend/

Implemented Go data plane, CF client and controller-owned audit service.

## Implemented components

- `internal/agentbridge`: shared route/configuration, with `a2a`, `mcp` and native `slim` implementation packages. These packages remain for native interoperability regressions; the standalone relay entry point is retired.

- `internal/core/mediation`: transport-neutral decision, static failure posture and final evidence lifecycle.
- `internal/envoy`: HTTP filter lifecycle, route configuration and peer binding. `cmd/ioc-sidecar-core` owns the Envoy ABI/shared library and shares the single `backend/go.mod` module with the other commands.
- `internal/shadihooks`, `cmd/ioc-shadi-hooks`: experimental mTLS endpoint adapting hosted SHADi authorization gates to the same mediation service; no native SLIM dependency in Go.
- `pkg/cfenforcement`: CF's published reference-only API and metadata-key registry.
- `internal/runtimeconfig`: environment configuration shared by the enforcement adapters.
- `internal/auditjournal`: best-effort asynchronous journal client and bounded queue.
- `internal/auditcodec`: canonical protobuf mapping and validation shared by journal and BFF.
- `internal/core/request`, `internal/bff`, `cmd/ioc-proxy-controller`: audit domain, PostgreSQL,
  internal gRPC append/read and read-only HTTP BFF.
- `internal/auditmtls`: certificate identity and authorized journal writers.

The unused earlier `core/enforcement` wrapper was removed. `core/mediation` owns the runtime
decision lifecycle; `pkg/cfenforcement` owns the CF wire client and metadata registry.

## Package layout and dependencies

```text
internal/
  agentbridge/
    config.go, route.go
    a2a/                 executor and one-shot handler
    mcp/                 tools session and JSON-RPC validation
    slim/                native transport, identity and runtime composition
  envoy/                 HTTP adapter, route selection and peer binding
  shadihooks/             authenticated hosted authorization adapter
  runtimeconfig/         shared runtime settings
  auditjournal/          asynchronous journal delivery
  auditcodec/            protobuf conversion and validation
  auditmtls/             journal client/server identity
  bff/grpc/              audit append/read transport and HTTP gateway backing
  core/mediation/        shared enforcement lifecycle
  core/request/          audit domain and repository interfaces
    postgres/            persistence implementation
```

Protocol packages depend on shared AgentBridge route definitions and the mediation core;
the parent AgentBridge package does not import its protocol children. Only `agentbridge/slim`
imports native SLIM bindings and requires the `slim` build tag. Envoy and AgentBridge share
configuration, audit delivery and wire mapping without importing each other's adapters.
Keep tests beside the package they exercise and fixtures under its `testdata/` directory.
Public import paths under `pkg/` are preserved; generated code under `api/server/` stays generated.

## Runtime and targets

Each enforcement runtime owns its CF client and journal connection. The controller owns the database.
Journal mTLS is default; local plaintext requires explicit paired flags. The bounded volatile
queue can drop any record, including a block record. Nothing emits content/traces into CF ingestion.

Hosted AgentBridge uses `cmd/ioc-shadi-hooks`; the old standalone relay, runtime image and publication are removed. The reference demo harness is
maintained separately and does not itself establish E2E qualification. Supervisor and Kubernetes
operator remain targets.
Go is the selected data-plane language (ADR 0030). Rust is used by the traceparent extension and,
as an experimental exception in ADR 0039, the demo's trusted SHADi host. That host calls the Go
adapter; it does not implement CF policy, the controller or another journal.
The proxy ships no eBPF loader. See [architecture](../docs/architecture.md).

## Build and run

Use root `make build` for the controller and ordinary Go packages, and `make test` for all
untagged tests, including the sidecar command. All commands share `backend/go.mod` and
`backend/go.sum`; no Go workspace or nested module is needed.
The Linux Envoy ABI uses `make sidecar-build` with the
`envoy` build tag, cgo and `c-shared`; ordinary Go unit tests do not load the plugin into Envoy.
See [deployment guide](../deployments/README.md) for local Compose and external CF setup.

Build hosted authorization with `make shadi-hooks-image` and validate it with
`make shadi-hooks-image-test`. Native protocol regressions use `make native-interop-test`
or the test-only `Dockerfile.native-interop`; no relay executable is shipped.
