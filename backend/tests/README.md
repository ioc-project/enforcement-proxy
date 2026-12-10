<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Backend test layout

All `*_test.go` files live below an owning `tests/` directory, including command and
fixture-program tests. No directory mixes implementation `.go` files and `*_test.go` files.
Go treats every directory as a separate package, so suites use exported behavior and explicit
production dependencies for clocks, transports, admission, activation and lifecycle operations.
No overlays or package-name tricks are required. See the official
[`testing` documentation](https://pkg.go.dev/testing) and
[`go test` package model](https://go.dev/src/cmd/go/internal/test/test.go).

Adapter suites use scenario subdirectories such as `tests/authorization`, `tests/response`,
`tests/activity`, `tests/transport` and `tests/invariants`. Shared constructors and fake clients
live in `tests/internal/testsupport`, confined to the adapter's test tree. Controller suites
use lifecycle/journal observations and scoped dependency injection rather than private fields.
CF suites live in `pkg/cfenforcement/tests/{client,tls}`. The Envoy command's suites live in
`cmd/ioc-sidecar-core/tests`; its reusable host wiring belongs to `internal/host`.

`integration/operator` qualifies actual native Istio/Go/Wasm Pods through the Kubernetes API,
admission checks and the operator's public probe. It requires `TEST_OPERATOR_KUBECONTEXT`,
`TEST_OPERATOR_NATIVE_NAMESPACE` and `TEST_OPERATOR_NATIVE_RELEASE`; the deployment defaults
to `source`, with an optional `TEST_OPERATOR_NATIVE_DEPLOYMENT` override.

`integration/cfenforcement` calls the configured real CF service using its public Go client.
It requires `TEST_CF_ENFORCEMENT_ADDRESS` and the existing `TEST_CF_ENFORCEMENT_*` identity
and activity settings. The integration driver retains its `live-cf` check through this package.

Run all ordinary package/fixture checks from the repository root with `make test`, or from
`backend` with `go test ./...`. Targeted checks must include children, for example
`go test ./internal/adapters/envoy/...` or `go test ./pkg/cfenforcement/...`.
Go discovers the suites directly, without wrappers or overlays.
The CF client suite serializes a mediated A2A request and its audit, then runs a
separate Go test pinned to the previous CF API and CFN (`a5d837076975`). The
reader checks the legacy destination and activity IDs and calls the CFN audit
validator. This test runs in the ordinary backend suite without a CF service.

External-service suites skip unless their required environment
is configured. A skipped suite is not live-service evidence.

`integration/helm` renders the chart locally with `helm template` and checks its resources.
It skips if Helm is unavailable and does not contact a Kubernetes cluster.

`integration/openshell` is opt-in native v0.1.6 Kubernetes gateway/sandbox proof. It uses an
existing authenticated client Pod and disposable sandbox, checks the real driver contract and
executes a bounded echo. The optional physical subtest uses the operator's actual CR/Pod/policy
observer. Prerequisites and the dated evidence scope are in the
[operator guide](../../deployments/helm/ioc-enforcement-proxy/operator.md#native-qualification-2026-11-10).

`fixtures/{adaptersetup,authorizationfixture,composedfixture,nativeguard,tracebridgefixture}` contains the isolated
qualification executables. Adapter setup and composed fixture implementations live in
`internal/application`, with external unit suites in `tests/`. Their command entry points stay separate from
production commands under `cmd/`. Integration Dockerfiles and runners build these fixture paths.

`support/auditpipeline` provides shared in-memory test infrastructure around the actual audit
delivery queue. Production packages do not import test support.

`support/operator` owns fake Kubernetes clients, topology inputs and process fixtures shared
across operator component suites. Implementation packages do not import it.
