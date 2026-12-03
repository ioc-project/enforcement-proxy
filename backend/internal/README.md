<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# backend/internal/

Private Go implementation packages. Commands compose these packages; trusted Rust
hosts own SHADi/SLIM transport outside the Go backend.

| Package | Current role |
|---|---|
| `nodeguard` | Kernel containment policy, signed receipts and admitted Pod/startup contracts |
| `nodeguard/runtime` | CNI execution, startup verification and private proxy supervision |
| `core/mediation` | Shared decision/failure/final-record lifecycle |
| `core/request` | Audit domain and nonblocking writer interface |
| `adapters/shadi` | Certificate-bound sender authorization and linked response ingestion |
| `adapters/envoy` | HTTP callback lifecycle, route loading and authenticated peer/cluster binding |
| `adapters/envoy/{activitycontext,routing}` | Activity carriers/span context and route/peer configuration |
| `adapters/openshell/{authentication,configuration}` | JWT authentication and protected middleware configuration |
| `adapters/shadi/{configuration,diagnostics}` | Verifier configuration and delivery/health diagnostics |
| `activity` | Activity snapshot, reference and publisher interface used by the SHADi provider |
| `operator` | Stable Kubernetes operator API facade |
| `operator/controller` | Scoped identity adoption, adapter setup, physical qualification and lifecycle |
| `operator/probe` | Native Pod probes and successful observations scoped to one reconciliation |
| `operator/common` | Kubernetes controller configuration, release validation and deterministic naming |
| `operator/common/kube` | Shared scoped object operations, owner/reference checks and environment projection |
| `operator/envoy` | Pure Istio resources/templates, profile validation and admitted/native Envoy checks |
| `operator/envoy/discovery` | Read-only native topology and MCP loopback discovery |
| `operator/envoy/{install,qualification,contract}` | Installation resources, native qualification and shared adapter contracts |
| `operator/controller/{status,watches}` | Binding status publication and scoped event-to-request mapping |
| `operator/shadi` | Private credential protocol, trusted Pod projections and execution comparisons |
| `operator/shadi/runtime` | Native resources, credential custody, artifacts and qualification |
| `operator/openshell` | PKI/trust validation, gateway configuration and native resource projections |
| `operator/openshell/{native,state,topology,runtime}` | Native CLI/physical checks, protected receipts, workload planning and owned resources |
| `reconciler` | Docker installation supervision, adapter generation and protected physical receipts |
| `reconciler/declaration` | Canonical identity schema, revision and exact scoped owner binding |
| `reconciler/environment` | Bounded literal dotenv input without shell or Compose interpolation |
| `reconciler/configuration` | Resolved installation setup, enrollment input and identity projection |
| `reconciler/runtime` | Native Docker execution, replica fencing and adapter qualification |
| `reconciler/plan` | Compose normalization, replica expansion and adapter plans; owns embedded templates |
| `reconciler/material` | Immutable artifact generations and credential issuance |
| `reconciler/docker` | Bounded subprocess execution and authoritative inventory |
| `reconciler/docker/openshell` | Scoped native client, receipts, recovery and protected environment handoff |
| `reconciler/internal/{artifactfs,contract,pki}` | Private artifact storage, input constraints and certificate primitives |
| `adapters/openshell` | Authenticated upstream OpenShell request/response mediation |
| `protocolcontext` | A2A/MCP activity context parsing and propagation |
| `runtimegate` | Generation and physical-instance admission validity |
| `runtimeconfig` | CF, audit and capture environment settings shared by adapters |
| `auditdelivery` | Bounded volatile queue and direct CFN append |
| `transporttls` | Private adapter transport TLS helpers |
| `auditcodec` | CF-owned protobuf mapping and audit validation |

SHADi, Envoy and OpenShell stay outside the transport-neutral core. Adapter setup helpers
do not import their controller, so physical lifecycle and activation retain one owner without
package cycles. No CE registry, policy evaluator, direct CE client or eBPF loader belongs here.
See [architecture](../../docs/architecture.md).

All suites live below each owning component's `tests/` directory and use explicit
production boundaries for lifecycle, clocks and transport. Use recursive package targets, such as
`go test ./internal/operator/...`, to execute both. See the [test layout](../tests/README.md).
