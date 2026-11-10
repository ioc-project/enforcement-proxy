# backend/

Go enforcement adapters, controller and CF-owned clients. The OSS proxy has no local database,
BFF, settings/query API or proxy-owned protobuf service. CFN owns audit persistence.

## Implemented components

- `internal/core/mediation`: transport-neutral allow/block, failure posture and final evidence lifecycle.
- `internal/core/request`: audit records and writer interfaces used by enforcement.
- `internal/envoy`, `cmd/ioc-sidecar-core`: HTTP filter and Envoy shared library.
- `internal/shadiverifier`, `cmd/ioc-shadi-verifier`: private mTLS sender authorization and linked replies.
- `internal/openshellmiddleware`, `cmd/ioc-openshell-middleware`: authenticated OpenShell middleware.
- `pkg/cfenforcement`: published CF disposition/append clients and committed receipt validation.
- `internal/auditdelivery`: bounded volatile queue, transient retries and independent delivery diagnostics.
- `internal/auditcodec`: CF-owned protobuf conversion and domain validation.
- `internal/transporttls`: private transport TLS helpers retained for SHADi.
- `internal/runtimeconfig`: enforcement and direct CFN delivery configuration.
- `internal/activity`: proposed-activity spans and bounded OTLP export.
- `internal/operator`, `internal/reconciler`, `cmd/ioc-operator`: scoped workload adoption and protected installation lifecycle.

Envoy, SHADi and OpenShell share the Go core and audit delivery. Trusted Rust hosts own SLIM
transport outside this module. The generated API tree contains external OpenShell bindings;
CF protobufs come from the pinned upstream Go module.

## Runtime

Each adapter uses the protected `CF_ENFORCEMENT_*` connection for disposition and audit append.
`AUDIT_QUEUE_CAPACITY` (default 256) and `AUDIT_RPC_TIMEOUT` (default 2s) bound the volatile
best-effort delivery queue. CFN receipt validation acknowledges remote commit. Audit outages do
not suspend enforcement or controller activation; queue overflow, permanent rejection and restart
can lose records. There is no disk fallback, local reader or runtime destination switch.

The pinned CFN contract supports OpenShell audit variants. Conversion preserves middleware
authorization, local rejection and linked response observations; native-flow qualification
remains separate (`hck.2`). See the
[audit contract](../docs/specs/audit-persistence-settings.md) and
[ADR 0047](../docs/decisions/0047-cfn-only-audit-without-proxy-persistence.md).

The controller retains protected configuration, signer credentials and activation state. These
support installation safety and are separate from interaction/audit persistence.

## Build and run

Use root `make build` and `make test`; all commands share `backend/go.mod` and `backend/go.sum`.
The Linux Envoy ABI requires `make sidecar-build` with cgo and `c-shared`; ordinary Go tests
do not load the plugin into Envoy. `make proto-generate` regenerates only the external OpenShell
bindings. Tests that need live CF are opt-in; fixture success is not production qualification.

Configure [backend/.env.sample](.env.sample) in the process environment for native debugging
with `go run ./cmd/ioc-shadi-verifier`. Go does not load `.env` automatically.
Use root `make dev action=doctor` and `make dev action=up` for the controller-managed runtime;
its protected environment selects the adapter and identity file. CFN remains external.
See the [deployment guide](../deployments/README.md), [operator guide](../deployments/helm/ioc-enforcement-proxy/operator.md)
and [architecture](../docs/architecture.md).
