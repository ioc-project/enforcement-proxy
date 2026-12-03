<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Reconciliation packages

`reconciler` owns the durable multi-installation supervisor, deployment observation,
Docker controller state and activation. Existing exported entrypoints remain in
`api.go`; the concrete runtime and resolved deployment configuration have their
own packages.

The parent keeps `api.go`, `deployment.go`, `docker_controller.go` and `installations.go`.
`configuration/` owns setup and enrollment contracts. `runtime/` owns Docker command
execution, replica fences and Envoy/OpenShell apply, retirement and physical qualification.
Only `envoy` and `openshell` are supported; removed `shadi` input is rejected without fallback.
All test files live below an owning `tests/` directory. Lifecycle tests use public
constructors, injected platform/worker dependencies, durable journals and observed
worker channels instead of implementation-private state.

| Package | Ownership |
|---|---|
| `configuration` | Resolved Docker setup, native enrollment context, identity projection and owned receipt validation |
| `runtime` | Concrete Docker/replica/adapter execution, runtime qualification and retirement |
| `declaration` | Canonical identity input, revisions and exact scoped workload binding |
| `environment` | Bounded literal dotenv input |
| `docker` | Bounded native subprocess execution and authoritative Docker inventory |
| `docker/openshell` | Scoped native CLI, durable receipts, client recovery, trust files and private environment handoff |
| `plan` | Normalized Compose models, replica expansion, adapter plans and generated startup/configuration artifacts |
| `material` | Immutable generation publication, integrity verification and adapter credential issuance |
| `internal/contract` | Shared input constraints, strict JSON decoding and deterministic names/order |
| `internal/artifactfs` | Confined artifact reads, staged writes, permissions, integrity errors and directory synchronization |
| `internal/pki` | Installation certificate authorities, key parsing and leaf certificate issuance |

Dependencies flow from the parent controller to `configuration` and `runtime`.
The runtime consumes configuration, declaration, planning/materialization and the
native Docker/OpenShell boundaries; it never imports the parent controller.
`material` consumes `plan`, and the leaf packages never import the controller.
The OpenShell client retains separate owner-aware and trusted platform execution
operations. Their contexts carry the existing cancellation and timeout budgets.
Planning uses normalized deployment data and explicit identities; activation stays
with the parent controller. The Envoy bootstrap is embedded from
`plan/templates/envoy-bootstrap.json`.

Every `*_test.go` file lives below `tests/`, including kernel-startup compilation,
projection, credential and recovery validation suites. Narrow production boundaries
own immutable publication input (`material/publication`), credential identity
(`material/identity`), startup scripts (`plan/startup`), Docker projection
(`docker/inspection`), runtime observation (`runtime/observation`) and command input
resolution (`runtime/input`). Runtime execution and its native client retain separate
owner-aware and trusted platform operations. Tests exercise those operations through
normal APIs; the controller and supervisor keep their live state private.

External lifecycle fixtures read actual persisted state and journal JSON and record
injected worker start/completion channels. They do not expose or modify production
state maps. A simulated old persisted controller input is written to its journal and
loaded through the normal controller constructor.

Run `go test ./internal/reconciler/...` from `backend/` for these packages. These
checks do not establish live Docker, Kubernetes, OpenShell or CF qualification.
