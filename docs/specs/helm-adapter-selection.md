# Helm adapter selection

<!-- kind: source -->

Status: implemented packaging, updated 2026-10-26. Both local Kubernetes runtimes
were exercised with a CF contract fixture; production qualification remains open.
Tracked by Beads `ioc-scaling-enforcement-proxy-9ux`.

The accepted [automatic setup target](adapter-setup.md) will generate these adapter inputs from
deployment-supplied canonical IDs and discovered topology, including workload propagation and
continuous updates without CFN discovery. That controller is not yet implemented; the values and
manual configuration requirements below describe the current chart, not the target automation.

## Intent and boundary

Expose the same `shadi|envoy` adapter choice as the Docker demos in the existing
`ioc-enforcement-proxy` Helm chart. CF and OXP are external and never installed,
configured or given credentials by this chart. Mediation-core, PostgreSQL and the
optional Explorer UI remain shared across adapters in local debug profiles. Production targets
CFN-only audit with no proxy UI/database; the ingestion contract/client (`hck.2`, `hck.3`) and
production profile (`vpf.2`) remain open. Current chart defaults still select internal persistence.

The same chart also contains the [optional Istio adoption operator](../../deployments/helm/ioc-enforcement-proxy/operator.md).
`operator.enabled=false` is the default; enabling it adds operator resources under
`templates/operator`. `runtime.enabled=false` omits the adapter, journal, database
and UI for an operator-only release. Istio, the CASA CRD and the qualified artifact
bundle remain external. Operator settings live under `operator.*` and do not
change the meaning of the runtime adapter selector.

The SHADi option installs the Go authorization service, not a middle SLIM relay.
Trusted application hosts must already use our upstream AgentVerifier integration
and hold their own credentials. Installing this chart alone does not put an
arbitrary application's traffic under enforcement. Application instrumentation
publishes activities to external OXP; the proxy does not acquire an OXP client.

## Approach

Extend the existing chart with mutually exclusive templates. Separate charts
would duplicate mediation-core, database and UI configuration. A new umbrella chart
would add packaging complexity without owning any additional dependencies.

Keep `adapter: envoy` as the default to preserve existing Envoy installations.
Only `envoy` and `shadi` are accepted; invalid values fail rendering.

## Values contract

```yaml
adapter: envoy # or shadi
runtime:
  enabled: true
operator:
  enabled: false
proxy:
  cfAddress: cf.example.org:443
  cfTimeout: 2s
  failurePosture: fail_closed
shadi:
  replicaCount: 1
  config: "" # complete operator-owned JSON host/route registry
  tlsSecret: "" # existing Secret: ca.crt, tls.crt, tls.key
frontend:
  enabled: false
  apiBaseUrl: ""
```

Existing `proxy.*` CF, capture and failure-posture settings are reused by both
adapters to avoid renaming deployment inputs. Existing `journal.*`, database,
imagePullSecrets and UI configuration retain their meanings. Add `images.shadi`
for the Go verifier and `shadi.resources` with explicit requests and limits.

Envoy requires its current bootstrap and mediation specification. SHADi requires
non-empty JSON configuration and a TLS Secret reference, but never requires
Envoy bootstrap, workload TLS or sidecar specification. Structural JSON
checks reject malformed JSON, a non-object registry and missing/empty host/route arrays; the Go
runtime remains authoritative for certificate/identity/route validation.

SHADi requires `fail_closed` and a positive CF timeout in `s` or `ms` below its four-second
evaluation budget. Render-time validation rejects unsupported failure posture
and timeout values, matching the runtime instead of weakening its constraints.
The existing generic `application` container option is Envoy-only; supplying it
with SHADi fails explicitly rather than silently ignoring the application.

## Rendered resources

With `runtime.enabled=true`, both adapters install the existing mediation-core,
PostgreSQL Deployment/Service/PVC when `postgres.enabled=true`,
and optional UI Deployment/Service. `postgres.enabled=false` is supported for `NONE`/`CFN`;
it does not implement CFN delivery. Preserve their resource names and selectors
so changing adapter does not replace the database identity or storage claim.

Envoy installs its current proxy Deployment/Service and ConfigMap, with Go/Wasm
init containers. SHADi installs a verifier Deployment/ClusterIP Service on 8443
and a ConfigMap containing the host/route registry. No Envoy, Go-plugin or Wasm
runtime resources are rendered in SHADi mode; no verifier resources in Envoy mode.
The independently enabled operator may govern separate Istio workloads with either
runtime adapter selected.

The verifier sets `SHADI_VERIFIER_ADDRESS=:8443`, mounts configuration and server
mTLS credentials read-only, and consumes the shared CF and audit-journal settings.
Journal writer credentials are a separate Secret mount from host-facing server
credentials. Journal and host authorization require mTLS. CF uses TLS by default;
`proxy.cfAllowPlaintext=true` is the explicit local-development exception.
CF continues to use the runtime's existing system trust-store support; this
change does not promise a new custom CF CA/client-certificate interface.

Use the existing non-root, read-only filesystem, dropped-capabilities and
disabled service-account-token conventions. Configuration changes roll the
verifier using a ConfigMap checksum. Secret rotation requires an explicit
rollout, as with the current chart. TCP startup/readiness/liveness probes measure
listener availability only: there is no new plaintext health endpoint and no
claim that a probe establishes CF or journal health.

## Integration and operations

Supply example values/configuration for each adapter with clearly marked
placeholder identities, not demo credential generation or hard-coded policy.
Hosts connect to the verifier Service and validate its DNS certificate identity;
their URI SAN identities must match the registered host configuration. The
mediation-core's writer allow-list must authorize the verifier journal client.

Adapter switching requires an operator-controlled workload cutover: repointing
Envoy clients or configuring trusted SHADi hosts is external to this release.
A Helm upgrade alone cannot transparently switch the application's transport.
Database/PVC naming stays stable. The PostgreSQL PVC uses Helm's `keep` policy,
retaining data across uninstall/reinstall with the same release and credentials.
Existing releases require an upgrade to record that policy before uninstall.
The local helper removes retained storage only with `KUBERNETES_PURGE=true`;
uninstall is not a supported way to switch adapters.

OCI release preparation applies the SHADi digest to `images.shadi` and the optional
operator digest to `operator.image`, as well as recording both in `release.json`.
Keep amd64/arm64 image publication and add
both-adapter Helm validation to CI. Local Minikube image build/load helpers must
make the selected adapter image available; no cluster changes run without an
explicitly selected context and required inputs.

## Verification and acceptance

- Default Envoy rendering remains compatible with existing inputs and tests.
- Both adapters render and lint with the UI enabled and disabled.
- SHADi can render without any Envoy configuration and vice versa.
- Invalid adapter, missing required inputs, incompatible application composition
  and invalid SHADi posture/deadline are rejected with useful errors.
- Rendered resources never contain CF/OXP workloads, fixtures, generated Secrets
  or plaintext journal settings. CF TLS is on by default; `proxy.cfAllowPlaintext`
  is a local-development switch, set only by `deployments/local/minikube/values.yaml`.
- Tests verify SHADi identity-registry mount, distinct TLS mounts, private Service,
  security settings, probes and rollout checksum.
- Switching rendered adapters preserves mediation-core/database/UI names and PVC;
  release preparation pins every selected image by digest.
- Offline Helm tests and CI gates establish packaging behavior only. A separate
  explicitly authorized Kubernetes qualification must exercise actual host
  allow/block/CF outage and linked audit evidence before claiming live support.

## Non-goals

The runtime adapter templates install no CF/OXP, SLIM node, trusted application
hosts or demo MAS. The optional operator composes selected workloads through an
existing Istio installation; it does not install Istio or an admission webhook.
No new public API, universal non-bypassability or production security qualification
is implied. Native MCP/LLM application wiring belongs to the demos and external hosts.
