# 0037 — Istio is the first automatic Kubernetes injection substrate

**Status:** Proposed — 2026-09-23. Tracked by `9xf.4`; implementation remains `9xf.2`.
If accepted, this decision amends [0035](0035-proposed-delivery-sequencing.md) only by allowing
automatic Kubernetes injection to re-enter as an independent workstream after the validated
explicit deployment. It does not add injection to the December release gate or replace the
explicit Helm path.

## Context

The explicit Kubernetes package from `9xf.3` now proves the Envoy composition: the Go mediation
filter runs on configured inbound and outbound routes, the Rust Wasm extension creates a missing
`traceparent`, and the sidecar sends audit records to the controller journal. The package creates
its own Envoy Deployment or composes an application into that pod. It does not adopt an existing
`MultiAgentSystem` workload.

`9xf.2` carries the later adoption target. Creating or updating a `MultiAgentSystem` must bring its
declared Kubernetes workloads under mediation through a deployment change, without changing agent
source code or repointing agent destinations. [ADR 0008](0008-white-box-and-black-box-operating-models.md)
defines that as the black-box adoption model. [ADR 0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)
requires transparent arrival: the agent still addresses the real peer and the deployment redirects
traffic through the Envoy filter adapter.

The sibling `ioc-proxy` repository demonstrates one useful mechanism. Its Go operator patches
Deployments for Istio injection, installs filter artifacts through shared volumes, and creates
workload-scoped Istio resources. That implementation also owns Cognition Engine service and chain
CRDs and runs an aggregator in the operator process. Those responsibilities conflict with this
repository's accepted boundaries:

- [ADR 0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) assigns CE selection,
  ordering and aggregation to CF and retires proxy-side CE service and chain CRDs;
- [ADR 0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) makes the Go controller the
  audit boundary; and
- [ADR 0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) fixes the Envoy
  composition and leaves installation and orchestration open.

The `MultiAgentSystem` resource identifies applications, workload names and service endpoints. It
does not contain the complete mediation route table required by ADR 0030: paths, item kinds,
operator-owned source and destination identities, authenticated source bindings and resolved
upstream clusters. The operator must not invent these values or accept them from request headers.

## Decision

### Istio supplies pod injection and traffic redirection

The first `9xf.2` implementation uses Istio sidecar mode as its Kubernetes injection substrate.
Istio's admission webhook creates the `istio-proxy` container and its traffic-redirection init
configuration. The enforcement operator does not implement a second generic pod-injection webhook
or its own iptables lifecycle.

The operator watches `casa.io/v1alpha1` `MultiAgentSystem` resources read-only. For each declared
application it resolves the same-namespace Deployment named by
`spec.apps[].kubernetesWorkloadName`. It patches only that Deployment's pod template and creates
workload-scoped configuration. The existence of a `MultiAgentSystem` is the adoption signal; the
operator does not scan or inject arbitrary cluster workloads.

The patch is declarative and idempotent. It enables Istio injection with the pod-template label,
installs the immutable Go filter through an init container and a shared volume, mounts the rendered
`SidecarSpec` and journal client credentials into `istio-proxy`, and stamps a configuration hash so
changes produce a normal Deployment rollout. The operator also creates the workload-scoped
`EnvoyFilter` and `WasmPlugin`. Operator labels and annotations identify every field and resource
it owns. A second reconciler must not manage the same workload.

Istio versions, its Envoy build and the enforcement artifacts are pinned as one qualified set. The
qualification must prove that the injected Envoy exposes `envoy.filters.http.golang`, loads the Go
shared library with a compatible ABI, and loads the Wasm module. A stock Istio proxy image is not
assumed compatible. The implementation may select a qualified custom proxy image through supported
Istio injection configuration, but it must not rely on an untested image substitution.

The current GHCR Wasm image is an installer for the explicit chart. The automatic path does not
assume that image is a valid Istio OCI Wasm artifact. Its release pipeline must publish a pinned
WasmPlugin-compatible OCI artifact or prove an equivalent supported packaging path before runtime
qualification.

### The mediation configuration remains explicit

Automatic injection does not make route configuration implicit. Each adopted MAS references a
namespaced ConfigMap through the `ioc.cisco.com/sidecar-spec-config-map` annotation. The ConfigMap
contains a valid `SidecarSpec` under `sidecar-spec.yaml`. The operator copies and renders that source
into a per-workload ConfigMap; it does not derive paths, item kinds, peer identities or trust
bindings from traffic.

The chart may provide a default ConfigMap reference for a namespace, but a missing, ambiguous or
invalid reference stops reconciliation for that workload. The operator emits a Kubernetes Event
and leaves the Deployment unchanged. It must not inject an Envoy that silently passes configured
traffic because it lacks a valid route table.

The rendered filter chain preserves ADR 0030:

1. the Rust Wasm extension runs before the Go mediation filter;
2. the Go filter runs before `envoy.filters.http.router` for inbound and outbound traffic; and
3. the Go plugin receives only the `SidecarSpec` path and direction through its plugin
   configuration.

`EnvoyFilter` and `WasmPlugin` resources remain scoped to the selected workload labels. The
operator rejects an empty or non-unique Deployment selector because an Istio resource with a broad
selector could affect unrelated pods.

### CF and audit ownership do not move into the operator

Injected filters call the configured CF enforcement endpoint and apply the returned
`Disposition`. The operator creates no CE registry, CE service CRD, CE chain CRD or local policy
engine. It does not select or call Cognition Engines.

Injected filters append records to the existing controller journal over mTLS. The controller keeps
the PostgreSQL-backed query API that exposes records across pods. The operator may provision or
reference the controller Service and the required Secret names, but it does not embed the audit BFF,
journal server or database client. This preserves the shared control-plane boundary from ADRs 0021
and 0029 while satisfying `9xf.2`'s cluster-wide audit outcome.

### Reconciliation and failure behavior

The operator reports a workload as adopted only after the replacement pods are ready, contain the
injected proxy, expose the expected filter configuration, and can reach the journal endpoint. A
patched Deployment or a running `istio-proxy` container alone does not prove mediation.

Configuration, artifact, selector, secret, Istio-API and ABI failures leave the MAS unqualified and
produce Events and metrics. The operator does not claim coverage for those workloads. Existing pods
may continue to serve during a Deployment rollout, so initial adoption does not establish a
zero-gap cutover or full non-bypassability. A later rollout strategy or admission gate may strengthen
that property after separate threat-model and availability work.

The first implementation does not remove mediation automatically when a MAS or its binding
disappears. Automatic removal could turn a configuration error into a silent bypass. De-adoption
requires an explicit operator action and remains a separate lifecycle decision.

### Release and packaging relationship

The explicit `ioc-enforcement-proxy` chart remains supported and remains the December Kubernetes
release path under ADR 0035. The automatic path is opt-in and packaged separately or behind a
disabled operator section so installing the explicit chart cannot acquire cluster-wide RBAC or
mutate workloads by default.

Accepting this ADR moves `9xf.2` from deferred to planned implementation. It does not make `9xf.2`
a prerequisite of `58t.7`, change the 2026-12-15 scope, or claim that automatic injection has been
implemented or validated.

## Validation gates

Implementation evidence must include all of the following before `9xf.2` closes:

- unit tests for MAS-to-Deployment resolution, owned-field patching, idempotence, conflicts and
  invalid `SidecarSpec` references;
- rendered Helm validation for service accounts, least-privilege RBAC, Istio resources, immutable
  images, Secrets by reference and operator-disabled defaults;
- a clean Minikube installation with a pinned Istio version and a test-owned MAS contract surface;
- proof that applying the MAS and its mediation configuration rolls an otherwise unchanged
  application Deployment to pods containing the qualified Envoy composition;
- independent upstream assertions for allow, explicit block and fail-closed CF failure;
- one expected final controller audit record per request, with no duplicates or observed journal
  drops in the controlled run; and
- recorded visibility boundaries, versions and commands.

The test-owned MAS surface is validation input. The production chart does not install an example
MAS, a fake CF or a policy fixture. Real CF and production-CE qualification remain under `58t.7`
and deployment release work.

## Alternatives considered

### Port the sibling operator unchanged

Rejected. Its deployment mutation code is useful reference material, but its CE CRDs, chain
orchestration and operator-hosted aggregation violate ADRs 0015 and 0029.

### Build a dedicated mutating admission webhook and standalone Envoy sidecar

Deferred. This would remove the Istio dependency but would make this project own admission
certificates, pod mutation ordering, traffic redirection, proxy bootstrap and upgrade compatibility.
That is a larger security and operations surface than `9xf.2` needs for its first implementation.

### Use Cilium's node-local Envoy

Rejected for `9xf.2`. Cilium is a separate flavor under ADR 0007 and the `edg` epic. A node-local
Envoy does not satisfy the per-workload sidecar-injection decision, and its ability to host this Go
filter, Wasm module and audit path remains unproven.

### Infer a complete route table from `MultiAgentSystem`

Rejected. The resource does not provide all identities, paths, item kinds, trust bindings and
upstream cluster data required by the enforcement contract. Guessing those values would weaken
the explicit coverage boundary and allow request data to influence operator-owned identity.

## Consequences

- Automatic adoption gains an external Istio dependency and a qualified Envoy/Istio version
  matrix. Clusters that refuse Istio sidecars use the explicit chart or a different flavor.
- Application source and destination addressing remain unchanged. Operators add the MAS resource
  and explicit mediation configuration as deployment data.
- The new operator has cluster-level watch and Deployment-patch privileges. Its chart must scope
  writable resources as tightly as Kubernetes permits and keep mutation disabled by default.
- The explicit route table remains reviewable, deterministic and consistent with the proven
  `9xf.3` data plane.
- This decision establishes an initial injection mechanism. It does not establish opaque TLS
  visibility, arbitrary protocol coverage, zero-gap adoption, non-bypassability, CF trace export or
  automatic de-adoption.
