# Installation controller

The controller owns automatic adapter setup for exact workload references in its
configured namespace scope. Set a stable `operator.installationID`,
`operator.workloadNamespaces` and controlled `operator.runtime` CF connection and audit-queue settings.
Envoy additionally needs qualified `operator.release.bundleConfigMap` and existing
`operator.istio.telemetryProvider`; native SHADi does not. External transport trust
remains an installation requirement.

Native SHADi also requires `operator.runtime.SHADI_HOST_IMAGE`,
`SHADI_MCP_HOST_IMAGE` and `SHADI_VERIFIER_IMAGE`. Supply qualified immutable
`repository@sha256:<digest>` references for the trusted A2A host, native MCP host
and Go verifier respectively. These installation-wide inputs are deliberately
empty in the chart; missing or mutable references keep bindings inactive with
`SHADiRequiresQualifiedImmutableImages`. The operator image carries the pinned
identity helper; there is no per-MAS host registry to author.

`operator.identities` maps protected ConfigMap names to entries containing:

- `namespace`: one selected workload namespace.
- `adapter`: `envoy` or `shadi`.
- `identity`: literal shared canonical identity YAML/JSON.

The chart labels each object `ioc.cisco.com/identity-config: "true"` and preserves
identity bytes under `identity.yaml` in the operator namespace. Its other keys are
`namespace` and `adapter`. See
[example values](examples/automatic-identities.values.yaml). Supply existing MAS,
agent, MCP and external provider IDs once, with `workspace: default` and exact
`kubernetes:<namespace>/Deployment:<name>` references. Application connections
supply topology; no handwritten routes, display-name joins or registry reads occur.
An explicit empty workload array requests safe retirement, not bypass or data loss.

Protect catalogue writes from workloads. Scoped RBAC covers Deployments, Pods,
Services, EndpointSlices, credentials, generated adapter objects and binding
status. CA signing keys remain controller-only Secrets. Each runtime receives
only its own immutable public configuration and leaf credentials. Binding API
access uses a dedicated, nondefault, exclusive workload ServiceAccount and a
get-only Role selecting the exact binding resource name. The projected API token
mount belongs only to the protected adapter, never the application container.

The controller stages a generation, coordinates workload recreation, checks actual
Pod/owner/endpoint and adapter receipts, and publishes matching activation state.
A 30-second validity lease bounds stale operation. Runtime readers poll the exact
protected binding asynchronously, keep a monotonically bounded local gate and
check it before effects. Cached configuration and eventual projected ConfigMaps
cannot renew this gate. Invalid input, observation gaps, conflicting declarations
or incomplete coverage suspend admissions; `Active` is not CFN membership proof.

The chart optionally owns the namespaced `MediationBinding` CRD, retained through
uninstall. Grant one Helm release ownership of an existing CRD; do not let several
releases create it. `operator.crd.create=false` uses the already-installed schema.
Runtime gate fields must be present in that schema or the API server will prune
activation state. The CRD is namespaced and the chart grants no ClusterRole.

Offline Helm rendering and tests establish packaging/schema compatibility. They
are separate from live adapter, trust, CE semantics and failure-matrix acceptance.

## Configuration updates

Atomically replace the protected identity input or installation policy. The controller revokes
old admissions before applying a replacement, propagates the identity envelope and generated
artifacts, rolls affected workloads and qualifies current owners, endpoints and native adapters.
A replacement Pod receives no inherited grant. Runtime gates check the generation and bounded
lease before authorization and before effect; observed revocation invalidates held ALLOW results.
There is no manual profile or administrator-approval path. Removing the final identity member
retires its binding while retaining interception and application data.

## Istio transport correlation

Generated Istio chains use preserve-mode Wasm, the native active-span header bridge, the Go
filter and router in that order. The bridge exposes the HCM's active trace/span IDs to Go;
Go consumes and strips its internal headers. The router injects the actual tracer carrier.
Native Observe activity references remain application-owned and distinct from this transport
correlation. Select the qualified telemetry provider and release bundle; generating the chain
does not establish a new live continuity measurement.

Audit delivery goes directly to CFN. `AuditCFNReachable` is diagnostic and does not gate
admission or activation; failed delivery retries in bounded volatile memory, with possible loss.
