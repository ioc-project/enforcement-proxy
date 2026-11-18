# 0037 — Istio is the first automatic Kubernetes injection substrate

**Status:** Accepted — 2026-09-24. Tracked by `9xf.4`; implementation remains `9xf.2`.
This decision amends [0035](0035-proposed-delivery-sequencing.md) only by allowing
automatic Kubernetes injection to re-enter as an independent workstream after the validated
explicit deployment. It does not add injection to the December release gate or replace the
explicit Helm path.

**Current implementation clarification — 2026-11-18:** scoped Istio adoption is implemented.
[0044](0044-automatic-adapter-discovery-and-continuous-reconciliation.md) replaces the original
MAS discovery/manual setup inputs with supplied canonical identities and native workload
reconciliation; [0047](0047-cfn-only-audit-without-proxy-persistence.md) removes the internal
journal in favor of direct CFN delivery. The original context below records the September
baseline. See [automatic setup](../specs/adapter-setup.md) for current behavior and qualification.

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
`EnvoyFilter`, `WasmPlugin` and workload-scoped `ProxyConfig`. Operator labels and annotations
identify every field and resource it owns. A second reconciler must not manage the same workload.

Istio versions, its Envoy build and the enforcement artifacts are pinned as one qualified set. The
qualification must prove that the injected Envoy exposes `envoy.filters.http.golang`, loads the Go
shared library with a compatible ABI, and loads the Wasm module. A stock Istio proxy image is not
assumed compatible. The implementation may select a qualified custom proxy image through supported
Istio injection configuration, but it must not rely on an untested image substitution.

The current GHCR Wasm image is an installer for the explicit chart. The automatic path does not
assume that image is a valid Istio OCI Wasm artifact. Its release pipeline must publish a pinned
WasmPlugin-compatible OCI artifact or prove an equivalent supported packaging path before runtime
qualification.

### Peer binding is a phase-zero compatibility gate

Operator implementation starts only after a pinned Istio and Envoy build passes a focused
compatibility test with real Istio mTLS. For inbound and outbound requests, the Go filter must
observe through Envoy `StreamInfo` the validated downstream certificate URI SAN and the resolved
upstream cluster required by the existing `SidecarSpec`. The observed values must match the
operator-owned source binding and destination route exactly. Forwarded identity headers, including
`X-Forwarded-Client-Cert`, are not identity inputs.

This gate also proves the Go shared-library ABI, Wasm loading and filter order in an injected pod.
Failure stops `9xf.2`; it does not permit a header fallback or a different interception mechanism
under this ADR. Selecting another mechanism requires amending or superseding this decision.

### Accepted outbound identity amendment — 2026-10-28

Rafael explicitly approved the protected Pod/ServiceAccount outbound design on
2026-10-28 and requested implementation. At his direction this is a dated
amendment to this ADR, without a new ADR. It replaces the earlier requirement
for an outbound **downstream** certificate; the inbound certificate/SAN gate
remains unchanged. See the [approved source contract](../specs/enforcement-contract.md#istio-local-outbound-identity).

Transparent local outbound HTTP uses an explicit `istio_local_workload` route
mode, protected mapping of namespace/Deployment UID/ServiceAccount/MAS/source,
kubelet-projected Pod UID and configuration hash, individual administrator
approval of the admitted Pod and its IPs, and native physical connection origin.
The binding must match before CF and again before forwarding. It must not use
caller identity headers, missing-TLS inference or `allow_insecure_local`.
Exact resolved upstream cluster and qualified destination TLS/SAN configuration
remain required. Traceparent composition remains Wasm → active-span bridge → Go
→ router; a native local-origin metadata accessor may precede Go.

The trusted Pod and sidecar share one identity boundary. This does not provide
isolation from a compromised application in that Pod or universal egress capture.
Administrators own admission, enforced CNI/network policy and mesh security;
activation requires qualification of the actual admitted Pod and configuration.
A replacement Pod inherits no approval. Disabling/draining is required before
changing protections; status reconciliation is not instantaneous revocation.

The earlier phase-zero and validation-gate references to downstream URI SAN in
both directions now mean authenticated inbound SAN and the protected local
outbound binding respectively. Acceptance of this amendment does not establish
implementation or deployed qualification. The specification records those states
separately. The [2026-10-29 run](../specs/enforcement-contract.md#integrated-kubernetes-identity-qualification--2026-10-29)
subsequently passed the scoped identity/transport gate with real admitted Pods,
Calico/Istio CNI and mesh mTLS. Production CF/CE and secure journal lifecycle
remain separate gates; this does not close the parent deployment qualification.

### The mediation configuration remains explicit

Automatic injection does not make route configuration implicit. Each adopted MAS names one
mediation profile through the `ioc.cisco.com/mediation-profile` annotation. The name resolves only
to a ConfigMap in the operator release namespace. The operator chart creates the profile catalog,
and its RBAC grants writes only to the cluster administrators responsible for enforcement policy.
A same-named ConfigMap in the MAS namespace has no effect. There is no namespace-wide default.

The profile contains one `<kubernetesWorkloadName>.sidecar-spec.yaml` entry per adopted workload,
plus the existing journal client Secret name and expected writer URI SAN for that workload. The
operator validates the complete `SidecarSpec`, including the MAS and agent IDs, path and item-kind
routes, exact source URI SAN bindings and upstream cluster names. It copies the validated bytes
unchanged into an operator-owned per-workload ConfigMap. There is no variable expansion or
request-derived rendering. This protected profile catalog is the operator-owned mapping required
by the enforcement contract.

A missing, ambiguous or invalid profile stops reconciliation for that workload. The operator emits
a Kubernetes Event, records a failed `MediationBinding` condition and leaves the Deployment
unchanged. It must not inject an Envoy that silently passes configured traffic because it lacks a
valid route table.

The operator release also owns one non-secret runtime ConfigMap. Its chart values set the CF
address and timeout, failure posture, mediated-body and audit-capture limits, redaction patterns,
journal address, queue capacity, RPC timeout, TLS server name and authorized journal writer URI
SANs. A workload-scoped Istio `ProxyConfig` injects those values into `istio-proxy` through its
`environmentVariables` field. The operator mounts the per-workload `SidecarSpec`, the Go shared
library and the referenced journal Secret with Istio's `sidecar.istio.io/userVolume` and
`sidecar.istio.io/userVolumeMount` annotations. Those annotations are alpha APIs, so their exact
behavior is part of the pinned-version qualification. Plaintext CF and journal modes are not
exposed.

The configuration hash covers the profile bytes, runtime configuration, immutable artifact
references and referenced Secret resource versions. A change to any of them produces a normal
Deployment rollout.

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
the PostgreSQL-backed query API that exposes records across pods. The operator references an
existing controller Service and existing per-workload journal client Secrets. It never creates
private keys, certificates, controller credentials or credential values. During reconciliation it
requires `ca.crt`, `tls.crt` and `tls.key`, parses the client certificate, verifies its client-auth
usage and exact URI SAN, and rejects a writer identity absent from the controller allowlist in the
operator runtime configuration. Certificate issuance and rotation remain the deployment's PKI
responsibility.

The operator does not embed the audit BFF, journal server or database client. This preserves the
shared control-plane boundary from ADRs 0021 and 0029 while satisfying `9xf.2`'s cluster-wide audit
outcome.

### Reconciliation and failure behavior

The operator chart installs an `ioc.cisco.com/v1alpha1` `MediationBinding` CRD. The operator creates
one binding per MAS application using a deterministic MAS-and-workload name. Its spec records the
MAS UID, Deployment UID, profile name and configuration hash. Its status exposes
`ProfileResolved`, `DeploymentPatched`, `ProxyReady`, `JournalReachable` and `Qualified`
conditions, with `observedGeneration`, reason and message fields. The binding is not owned by the
MAS through Kubernetes garbage collection, so deleting the MAS cannot erase the adoption record.

The operator reports a workload as adopted only when `Qualified=True`: the replacement pods are
ready, contain the injected proxy, expose the expected filter configuration and can reach the
journal endpoint. A patched Deployment or a running `istio-proxy` container alone does not prove
mediation. Kubernetes Events describe transitions, and fixed-label counters report failures by
reason; metrics must not contain MAS, workload or namespace names.

Configuration, artifact, selector, secret, Istio-API and ABI failures leave the MAS unqualified and
set `Qualified=False` on the binding. The operator does not claim coverage for those workloads.
Existing pods may continue to serve during a Deployment rollout, so initial adoption does not
establish a zero-gap cutover or full non-bypassability. A later rollout strategy or admission gate
may strengthen that property after separate threat-model and availability work.

The first implementation does not remove mediation automatically when a MAS or its profile
disappears. It retains the binding with `Qualified=False` and an `Orphaned` reason. De-adoption
requires an administrator to set `ioc.cisco.com/de-adopt` on the binding to its current
configuration hash. The operator rejects a stale or missing hash, removes only fields and resources
recorded as operator-owned, rolls the Deployment, and records `DeAdopted=True` after the replacement
pods are ready. A binding finalizer prevents deletion from bypassing this handshake.

### Release and packaging relationship

Naming correction, 2026-10-19: the command, binary and operator chart use `ioc-operator`.


The explicit `ioc-enforcement-proxy` chart remains supported and remains the December Kubernetes
release path under ADR 0035. The automatic path is packaged in a separate, opt-in
`ioc-operator` chart. That chart installs the operator, `MediationBinding` CRD,
least-privilege RBAC and its profile and runtime ConfigMaps. It does not install Istio, the explicit
proxy Deployment, the controller, PostgreSQL, a certificate issuer or credential values. Its
required values reference a pre-installed compatible Istio control plane, an existing controller
Service and existing Secrets.

Accepting this ADR moves `9xf.2` from deferred to planned implementation. It does not make `9xf.2`
a prerequisite of `58t.7`, change the 2026-12-15 scope, or claim that automatic injection has been
implemented or validated.

## Validation gates

The phase-zero peer-binding and ABI gate must pass before operator implementation begins. Complete
implementation evidence must then include all of the following before `9xf.2` closes:

- unit tests for MAS-to-Deployment resolution, protected-profile lookup, exact `SidecarSpec`
  copying, runtime configuration, Secret and certificate validation, owned-field patching,
  idempotence, conflicts and invalid references;
- rendered Helm validation for service accounts, least-privilege RBAC, Istio resources, immutable
  images, Secrets by reference, the separate chart boundary and absence of a default mediation
  profile;
- a clean Minikube installation with a pinned Istio version and a test-owned MAS contract surface;
- real Istio-mTLS proof that inbound and outbound filters observe the expected downstream URI SAN
  and resolved upstream cluster through `StreamInfo`, without using forwarded identity headers;
- proof that applying the MAS and its mediation configuration rolls an otherwise unchanged
  application Deployment to pods containing the qualified Envoy composition and complete runtime
  configuration;
- independent upstream assertions for allow, explicit block and fail-closed CF failure;
- one expected final controller audit record per request, with no duplicates or observed journal
  drops in the controlled run;
- `MediationBinding` condition transitions for success and each failed prerequisite, plus a
  hash-authorized de-adoption test; and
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
- The separate operator chart adds the `MediationBinding` API and depends on administrator-owned
  profiles, pre-existing workload certificates, a controller and a compatible Istio installation.
- The explicit route table remains reviewable, deterministic and consistent with the proven
  `9xf.3` data plane.
- This decision establishes an initial injection mechanism. It does not establish opaque TLS
  visibility, arbitrary protocol coverage, zero-gap adoption, non-bypassability, CF trace export or
  automatic de-adoption.
