<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# backend/

Go enforcement adapters, controller and CF-owned clients for IoC Enforcement Proxy. The OSS proxy has no local database,
BFF, settings/query API or proxy-owned protobuf service. CFN owns audit persistence.

## Implemented components

- `internal/core/mediation`: transport-neutral allow/block, failure posture and final evidence lifecycle.
- `internal/core/request`: audit records and writer interfaces used by enforcement.
- `internal/adapters/envoy`, `cmd/ioc-sidecar-core`: HTTP filter and Envoy shared library.
- `internal/adapters/openshell`, `cmd/ioc-openshell-middleware`: authenticated OpenShell middleware.
- `pkg/cfenforcement`: published CF disposition/append clients and committed receipt validation.
- `internal/auditdelivery`: bounded volatile queue, transient retries and independent delivery diagnostics.
- `internal/auditcodec`: CF-owned protobuf conversion and domain validation.
- `internal/runtimeconfig`: enforcement and direct CFN delivery configuration.
- `internal/operator`, `internal/reconciler`, `cmd/ioc-operator`: scoped workload adoption and protected installation lifecycle.

Envoy and OpenShell share the Go core and audit delivery. The SHADi/SLIM flavor is
removed under [ADR 0051](../docs/decisions/0051-retire-shadi-flavor-for-oss.md);
`shadi` selection is rejected without fallback. The generated API tree contains external OpenShell bindings;
CF protobufs come from the pinned upstream Go module.

## Folder ownership

| Folder | Responsibility and placement |
|---|---|
| `api/openshell/{extensionv1,middlewarev1}` | Generated external API clients. Keep their generated import paths and package boundaries. |
| `third_party/openshell/{proto,LICENSE,NOTICE.md}` | Pinned upstream schema sources, generation configuration and license/provenance. Regenerate bindings from these sources. |
| `cmd/ioc-{operator,openshell-middleware,sidecar-core}` | Separate executable or Envoy shared-library entry points. Sidecar `config` owns bootstrap settings, `internal/host` owns runtime wiring, and `tests/testdata` holds its Envoy fixture. |
| `internal/core/{mediation,request}` | Transport-neutral decision lifecycle and request/audit domain. |
| `internal/adapters/{envoy,openshell}` | Adapter data planes, with nested routing/activity context, authentication/configuration and diagnostics packages. |
| `internal/operator` | Stable API facade over `controller`, shared `common/kube` operations and adapter packages. Discovery, topology, runtime resources and protected state have nested packages; see [operator ownership](internal/operator/README.md). |
| `internal/reconciler` | Stateful installation supervisor with `declaration`, `environment`, `plan`, `material` and `docker/openshell` packages. The Envoy bootstrap belongs to `plan/templates`; see [reconciliation ownership](internal/reconciler/README.md). |
| `internal/{auditcodec,auditdelivery,logging,protocolcontext,runtimeconfig,runtimegate}` | Focused shared runtime services. Each package owns one concern; adapter-specific setup stays with its controller. |
| `tests/support/auditpipeline` | Audit-pipeline helpers shared by tests. |
| `tests/fixtures/{authorizationfixture,composedfixture,tracebridgefixture}` | Independent executable qualification fixtures. Keep fixture-specific helpers/tests together. |
| `pkg/cfenforcement` | Stable public CF enforcement/audit client package. |
| `tests/integration/{operator,cfenforcement}` | Opt-in suites against actual Kubernetes workloads and CF services. |
| `bpf/mcp_ingress` | One kernel feature with its C loader, shell lifecycle and boundary documentation. |

All unit tests live below a `tests/` child directory of their owning component as `*_test.go`.
Tests use exported behavior and explicit clock/transport/lifecycle dependencies. Each child
directory is a separate Go package. This uses the native
[`testing` package](https://pkg.go.dev/testing) and [`go test` package model](https://go.dev/src/cmd/go/internal/test/test.go).
`tests/integration` holds external-service and cross-package suites; its native Kubernetes and CF
checks retain their opt-in environment settings. Executable fixtures keep separate implementation and test directories.
All suites are discovered by `go test ./...`; targeted checks use `./path/to/package/...` to
include child suites. See [test layout](tests/README.md).

## Runtime

Each adapter uses the protected `CF_ENFORCEMENT_*` connection for disposition and audit append.
`AUDIT_QUEUE_CAPACITY` (default 256) and `AUDIT_RPC_TIMEOUT` (default 2s) bound the volatile
best-effort delivery queue. CFN receipt validation acknowledges remote commit. Audit outages do
not suspend enforcement or controller activation; queue overflow, permanent rejection and restart
can lose records. There is no disk fallback, local reader or runtime destination switch.

The pinned CFN contract supports OpenShell audit variants. Conversion preserves middleware
authorization, local rejection and linked response observations. The proxy codec rejects
retired sender-observation variants; CF-owned published oneofs and stored history remain
unchanged, with no migration or deletion of historical CF audit records. Named native demo campaigns
qualify their local flows; release qualification remains separate (`hck.2`). See the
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
of supported commands. Go does not load `.env` automatically.
Use root `make dev action=doctor` and `make dev action=up` for the controller-managed runtime;
its protected environment selects the adapter and identity file. CFN remains external
to the proxy runtime. The [setup CLI](../cli/README.md) provides image-based
installation with optional managed CF/SCOPE and CE services; it does not build this Go module.
See the [deployment guide](../deployments/README.md), [operator guide](../deployments/helm/ioc-enforcement-proxy/operator.md)
and [architecture](../docs/architecture.md).
