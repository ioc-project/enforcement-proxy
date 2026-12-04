<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Kubernetes operator packages

`operator.go` preserves the command-facing API. The implementation follows the state it owns:

| Directory | Responsibility |
|---|---|
| `controller` | Reconcile entry point, request observation, adapter orchestration, transitions and retirement. |
| `controller/tests/{canonical,openshell,ownership,audit,kubernetes}` | Public entry-point tests grouped by lifecycle/adapter concern, with shared fixtures in `tests/internal/fixture`. |
| `controller/activation` | Fresh authoritative observation contract and bounded activation grants. |
| `controller/status`, `controller/status/tests` | Binding condition publication, bounded diagnostic text, Events and reconciliation metrics. |
| `controller/watches`, `controller/watches/tests` | Scoped authoritative request mapping, binding predicates and event-routing tests. |
| `probe` | Fixed native Pod commands and per-reconciliation observation caching with bounded validity. |
| `probe/tests` | Public probe cache and deadline behavior using an injected observation clock. |
| `common` | Installation/release configuration and deterministic naming. |
| `common/kube` | Shared owner/reference validation, canonical environment projection, scoped binding observation and owned-object writes. |
| `common/kube/tests` | Public canonical environment projection tests. |
| `envoy` | Profile parsing and the existing adapter-facing compatibility surface. |
| `envoy/contract` | Shared Pod identity projection, volume comparison and injection-owner contract. |
| `envoy/install` | Owned-object storage, Istio resources, template mutation/restoration and MCP cluster/authority patches. |
| `envoy/qualification` | Replica/probe qualification, selector conflicts, active admin-dump, admitted Pod, redirect-process and MCP guard checks. |
| `envoy/participants` | Transitive native participant and endpoint barrier evaluated from an explicit topology plan. |
| `envoy/discovery` | Read-only native Deployment/Service discovery and loopback MCP integration. |
| `envoy/install/tests`, `envoy/qualification/tests`, `envoy/discovery/tests` | Public installation, qualification and discovery tests. |
| `openshell` | PKI/trust, gateway configuration, Kubernetes templates and API-default comparisons. |
| `openshell/native` | Fixed CLI transport, sandbox inventory and physical Kubernetes qualification. |
| `openshell/state` | Protected native receipt schema and persistence. |
| `openshell/topology` | Read-only workload, environment, Service and route planning. |
| `openshell/runtime` | Owned Kubernetes material/resources, managed Pods, original-workload quiescence and Service routing. |
| `openshell/tests`, `openshell/*/tests` | Public configuration, native, topology and runtime tests. |
| `backend/tests/support/operator` | Shared fake clients, input/configuration fixtures and process-security test data. |

Leaf packages import configuration and native Kubernetes interfaces, never the controller.
The controller supplies itself as `client.Reader`/`client.Client`, preserving its authoritative
`Get`/`List` behavior. Runtime mutation receives one revocation callback; the controller retains
the activation writer and passes the original transition phase. Authoritative `APIReader` and
clock dependencies retain their existing defaults.

Canonical inputs must select `envoy` or `openshell`; unsupported values are rejected
before resource mutation. Legacy SHADi bindings are migration tombstones, not Envoy
bindings: explicit retirement or migration is required before this operator can
reconcile their source again. Their grants are not renewed and their resources and
finalizers are retained. A foreign installation's bindings remain untouched.

All tests live in `tests/` child directories and import their owning production package.
Controller scenarios exercise `Reconcile`; component scenarios supply explicit clients,
observed-input plans and clocks to the same boundaries used by production. Private reconciliation
state remains internal. Shared fixtures stay inside test support paths. Run recursively so Go
also discovers child test packages:

```sh
go test ./internal/operator/...
```

The command runs from `backend`. Suites under `backend/tests/integration/helm` run local
`helm template` checks and skip if Helm is unavailable. The CF and native Kubernetes suites
remain opt-in through their existing environment settings; their absence is not live evidence.
