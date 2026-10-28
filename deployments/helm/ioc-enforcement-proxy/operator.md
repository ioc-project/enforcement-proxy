# Optional Istio workload adoption operator

The `ioc-enforcement-proxy` chart includes `templates/operator`, following the
`ioc-proxy` chart layout. Set `operator.enabled=true` to install the `ioc-operator`
binary, namespaced RBAC, protected runtime/profile ConfigMaps and the proxy-owned
`MediationBinding` CRD. The option is disabled by default. Install the authoritative
CASA `MultiAgentSystem` CRD and Istio sidecar substrate first. The operator reads
CASA resources; it owns no CE registry, CF policy orchestration or mediation-core database.

## Required configuration

Start from the `operator` section of [values.yaml](values.yaml). Choose
`operator.image.repository`/`operator.image.tag` (empty tag defaults to `latest`),
explicit `operator.workloadNamespaces`, an existing
`operator.istio.telemetryProvider` and `operator.release.bundleConfigMap`.
Workload namespaces must exist before installing their Roles. Supply CF, journal
and Collector addresses in `operator.runtime`. Enabling this option does not
install Istio, a Collector, the CASA CRD or an artifact bundle.

The release publisher supplies `bundle.json` in the selected ConfigMap in the
operator namespace: `id`, `istioVersion`, `envoyVersion`, digest-qualified
`proxyImage`, `goImage`, `wasmImage`, the Wasm file `wasmSHA256`, and `abiQualified`.
The operator rejects mutable artifact references or a bundle without explicit ABI
qualification. Qualification needs the exact Istio Envoy binary and plugin;
setting the flag alone is not proof. Workload owners select the bundle instead
of configuring four artifact environment variables.

The operator watches the selected release ConfigMap and reloads `bundle.json`
for each reconciliation. Updating that ConfigMap rolls adopted workloads to the
new validated artifact set without restarting the operator. Missing or invalid
bundles clear qualification and leave the existing workload template intact.
Runtime/bundle changes enqueue the selected scope; profile, workload, Pod and
Secret events enqueue the affected MAS/bindings. Foreign Istio selector changes
also recheck matching workloads, including a whole namespace for an unscoped
selector. Indexed MAS/binding event lookups use the manager cache explicitly;
custom field indexes are not sent to the Kubernetes API server. Normal
reconciliation reads keep their existing client behavior.

The protected `operator.profiles` catalogue maps ConfigMap names to entries named
`<deployment>.sidecar-spec.yaml`. Routes select `activity_profile: boundary` or
`external`, configured MAS/source/destination IDs, direction and resolved upstream
cluster. Both inbound and outbound route arrays are required, including an empty
array for an unused direction. JSON-RPC method selection allows control methods
to pass without a second authorization.

Boundary routes need `operator.runtime.BOUNDARY_ACTIVITY_ENABLED=true` and a
Collector traces endpoint. For application-owned external activities, set it to
`false`; no proxy OTLP exporter is required. For journal mTLS, include
`<deployment>.journal-secret` and `<deployment>.journal-writer-uri-san` in the
profile, create the workload Secret with `ca.crt`, `tls.crt` and `tls.key`, and
authorize its writer in the runtime allow-list. The operator validates the client
certificate and mounts it read-only; no key values enter annotations or status.
Plaintext routes, CF, journal or OTLP require
`operator.development.allowInsecure=true` and their individual runtime exceptions.

```sh
helm lint deployments/helm/ioc-enforcement-proxy -f operator-values.yaml
helm template enforcement deployments/helm/ioc-enforcement-proxy \
  --namespace ioc-enforcement-system -f operator-values.yaml
helm upgrade --install enforcement deployments/helm/ioc-enforcement-proxy \
  --kube-context <context> --namespace ioc-enforcement-system \
  --create-namespace -f operator-values.yaml
```

Keep `runtime.enabled=true` to include the proxy, mediation-core and selected
runtime components. Set `runtime.enabled=false` for an operator-only release
using existing runtime endpoints:

```yaml
runtime:
  enabled: false
operator:
  enabled: true
  workloadNamespaces: [agents]
  release:
    bundleConfigMap: qualified-release
  istio:
    telemetryProvider: existing-otel-provider
  runtime:
    CF_ENFORCEMENT_ADDRESS: cf.example.org:443
    AUDIT_JOURNAL_ADDRESS: journal.example.org:8081
    AUDIT_JOURNAL_TLS_SERVER_NAME: journal.example.org
    AUDIT_JOURNAL_WRITER_IDENTITIES: spiffe://example.org/agent
    OTEL_EXPORTER_OTLP_TRACES_ENDPOINT: https://collector.example.org/v1/traces
```

Complete the profile and workload Secret configuration for your deployment. Do
not use the chart's test values in production. Rendering checks neither running
filter order nor CF/CE evidence support. SHADi uses its own sender verifier/hosts;
enabling this operator is only for separately selected Istio workloads.

## Istio transport correlation

The operator composes preserve-mode Wasm, `ioc.active_span_bridge`, Go and the
router. The native bridge uses the HCM's active `%TRACE_ID%` and `%SPAN_ID%`
formatters and overwrites both internal ID headers, including empty values, before
Go reads them. The Go plugin explicitly opts into this bridge and strips its headers
on every request, including unmatched paths. Caller-supplied bridge headers cannot
select a trace. The configured tracing provider and sampling settings remain unchanged.

When an original HTTP `traceparent` exists, the Wasm/Go filters preserve it and
`tracestate`; malformed, empty or duplicate HTTP carriers do not get repaired by
bridge fallback. When it is absent, Go uses the active IDs for HTTP correlation
without constructing a wire carrier. The router injects the authoritative full
carrier later. Without an original carrier, missing or invalid active IDs leave
HTTP-reference requests without a usable reference, so they fail locally even under fail-open. Native A2A/MCP
activity carriers retain their existing validation and ownership.

For a boundary route without an original carrier, the IDs link the published
proposed-activity span to its transport parent. This correlation-only state carries
no sampled decision. The boundary publisher retains its explicit evidence-sampling
policy. Standalone bootstraps that do not opt into the bridge retain their existing
legacy fallback; this operator configuration does not change them.

Rebuild and qualify the operator, Go plugin and Wasm artifact together. Source
regressions cover correlation, original carriers, header stripping, missing-context
rejection and boundary parent linkage. These tests do not establish deployed Istio
trace continuity; see the [NOA validation record](../../../demos/mini-kube/noa/docs/validation.md)
for completed runs and remaining qualification.

## CRD ownership and chart migration

`operator.crd.create=true` installs the binding CRD with
`helm.sh/resource-policy: keep`. Disabling the operator or uninstalling the release
retains this CRD and its binding data. If it already exists outside this release,
set `operator.crd.create=false`; the chart does not take over its ownership.
Do not install multiple operators watching the same workload namespaces.

The former standalone `ioc-operator` chart is now this optional component. Move
its top-level values under `operator`, enable it and keep the existing release
name/namespace to preserve resource names. For an operator-only release, also set
`runtime.enabled=false`. If the CRD was provisioned by the old chart's untracked
`crds/` mechanism, set `operator.crd.create=false`. Never uninstall a live
controller merely to change chart paths. The NOA launcher selects these settings
and preserves the operator release name automatically.

## Adoption and removal

Annotate the CASA MAS with `ioc.cisco.com/mediation-profile: <catalogue-name>`.
Its declared applications supply `kubernetesWorkloadName` for existing Deployments
in the selected namespace. The operator patches templates for Istio injection,
Go/Wasm installers and profile/credential mounts, and creates workload-scoped
EnvoyFilter, WasmPlugin, ProxyConfig and Telemetry resources. Its ownership ledger
preserves unrelated template settings.

Inspect binding conditions `ProfileResolved`, `DeploymentPatched`, `ProxyReady`,
`JournalReachable` and `Qualified`. `InvalidRelease` and `InvalidProfile` retain
stable reason codes; their messages and warning events include safe validation
categories or known schema fields. Parser input, route values and credentials
are never included in these diagnostics. Proxy readiness requires active
inbound/outbound preserve-mode Wasm–active-span-bridge–Go–router composition,
including the bridge's overwrite configuration, and the expected artifact.
The configured ECDS entry alone cannot establish that its Wasm VM loaded: the
probe also requires an active VM, the binding's plugin runtime metrics, and the
traceparent metric created after successful plugin configuration. Missing runtime
metrics keep proxy readiness false, including a rejected plugin whose requested
configuration still appears in the dump. Journal
reachability requires acknowledged delivery of a real final record; idle workloads
can remain unqualified. Qualification also waits for the Deployment controller
to observe the current generation, converge updated/ready replica counts to
`spec.replicas` (default one), and expose the same number of current, ready Pods.
Partially created scale-ups and scaled-to-zero workloads cannot qualify.
`Qualified` is not policy semantics, upstream counts,
mTLS or production CF/CE qualification.

Removing a MAS/profile or toggling the chart option does not de-adopt workloads.
Explicit de-adoption requires `ioc.cisco.com/de-adopt` on a binding with its current
`spec.configurationHash`. The operator restores owned fields, waits for rollout
and removes its resources/finalizer. Review the selected binding and workload
before removing enforcement. Complete cleanup before retiring the controller.

The operator records the intended hash before creating resources or patching a
Deployment, so interrupted adoption retains hash-authorized cleanup. A deleting
binding with no hash can release only this operator's finalizer after checking
that no recorded adoption, owned resource, workload ownership label or ownership
ledger remains. Empty hash alone is not cleanup authorization; ambiguous/legacy
partial adoptions remain protected. Foreign finalizers and fields are preserved.
De-adoption waits for the observed generation and desired replica count too;
an explicitly scaled-to-zero Deployment must finish its full scale-down before
the finalizer is released.

## Focused Kubernetes controller qualification

`backend/internal/operator/reconciler_integration_test.go` contains the opt-in
API/cache/watch/RBAC lifecycle check.
Run it from `backend` against an explicitly selected existing cluster:

```sh
KUBECONFIG=/path/to/isolated-kubeconfig \
TEST_OPERATOR_KUBECONTEXT=<context> \
go test ./internal/operator -run '^TestOperatorKubernetesLifecycle$' -count=1 -v
```

It requires Helm, administrator access to create a temporary namespace and its
RBAC/token, and the already-installed CASA, binding and Istio CRDs. It renders
the chart's actual ServiceAccount/Role/RoleBinding resources into that namespace,
runs the controller under its ServiceAccount token, and checks API defaulting,
profile drift repair, mutable bundle watches, production event mapping through
the real cache and indexes, partial rollout refusal and RBAC boundaries. Related
Deployment/profile controls must map to the adopted MAS; cached unrelated Pod,
Secret and Deployment objects must map to no requests. Cleanup removes the temporary namespace.
The Deployments stay paused and synthetic Pods remain unscheduled. Its successful
test Probe isolates replica convergence; this check supplies no deployed
Envoy/filter, journal, secure transport or CF/CE qualification evidence.

The retired Financial Assistant is not restored. The
[NOA Minikube demo](../../../demos/mini-kube/noa/README.md) uses the current native
MAS and demo-ce with three governed A2A edges plus an MCP/LLM gateway. Its scoped
MCP packet guard belongs to demo packaging; enabling the operator does not install
that guard on arbitrary workloads. See its
validation guide for measured runtime evidence; this chart supplies packaging,
not production qualification.
