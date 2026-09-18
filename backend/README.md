# backend/

Implemented Go data plane, CF client and controller-owned audit service.

## Implemented components

- `internal/agentbridge` and `cmd/ioc-agentbridge`: one-shot A2A/SLIM relay using the shared core and journal.

- `internal/core/mediation`: transport-neutral decision, static failure posture and final evidence lifecycle.
- `internal/filter` and `cmd/ioc-sidecar-core`: Envoy Go HTTP adapter/shared library; configured routes only.
- `pkg/cfenforcement`: CF's published reference-only API and metadata-key registry.
- `internal/sidecar`: route/runtime configuration and best-effort asynchronous audit journal.
- `internal/core/request`, `internal/bff`, `cmd/ioc-proxy-controller`: audit domain, PostgreSQL,
  internal gRPC append/read and read-only HTTP BFF.
- `internal/auditmtls`: certificate identity and authorized journal writers.

`core/enforcement` is a thin earlier wrapper, not the traffic lifecycle; its missing metadata
support is a recorded gap. The shared mediation service is the runtime core.

## Runtime and targets

The Envoy filter owns the CF client and journal connection. The controller owns the database.
Journal mTLS is default; local plaintext requires explicit paired flags. The bounded volatile
queue can drop any record, including a block record. Nothing emits content/traces into CF ingestion.

The AgentBridge relay, image build and Compose profile are in main. The reference demo harness is
maintained separately and does not itself establish E2E qualification. Supervisor and Kubernetes
operator remain targets.
Go is the selected data-plane language (ADR 0030); Rust is the traceparent extension under `wasm/`.
The proxy ships no eBPF loader. See [architecture](../docs/architecture.md).

## Build and run

Use root `make build` and `make test`. The Linux Envoy ABI uses `make sidecar-build` with the
`envoy` build tag, cgo and `c-shared`; ordinary Go unit tests do not load the plugin into Envoy.
See [deployment guide](../deployments/README.md) for local Compose and external CF setup.

Build the native relay with `make agentbridge-image` and validate it with
`make agentbridge-image-test`. Configure `backend/.env.sample` and read the
[deployment guide](../deployments/README.md).
