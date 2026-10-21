# Helm adapter selection

<!-- kind: source -->

Status: implemented packaging, 2026-10-09. Not Kubernetes runtime-qualified.
Tracked by Beads `ioc-scaling-enforcement-proxy-9ux`.

## Intent and boundary

Expose the same `shadi|envoy` adapter choice as the Docker demos in the existing
`ioc-enforcement-proxy` Helm chart. CF and OXP are external and never installed,
configured or given credentials by this chart. Mediation-core, PostgreSQL and the
optional Explorer UI remain shared across adapters.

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

Both adapters install the existing mediation-core, PostgreSQL Deployment/Service/PVC
and optional UI Deployment/Service. Preserve their resource names and selectors
so changing adapter does not replace the database identity or storage claim.

Envoy installs its current proxy Deployment/Service and ConfigMap, with Go/Wasm
init containers. SHADi installs a verifier Deployment/ClusterIP Service on 8443
and a ConfigMap containing the host/route registry. No Envoy, Go-plugin or Wasm
resources are rendered in SHADi mode; no verifier resources in Envoy mode.

The verifier sets `SHADI_VERIFIER_ADDRESS=:8443`, mounts configuration and server
mTLS credentials read-only, and consumes the shared CF and audit-journal settings.
Journal writer credentials are a separate Secret mount from host-facing server
credentials. TLS cannot be disabled for CF, journal or host authorization.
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
Database/PVC naming stays stable; chart uninstall retains its existing documented
storage behavior and is not a supported way to switch adapters.

OCI release preparation must apply the published SHADi digest to `images.shadi`,
not merely list it in `release.json`. Keep amd64/arm64 image publication and add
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

No CF/OXP, SLIM node, application hosts or demo MAS deployments. No automatic
injection, operator, Istio, new public API, universal non-bypassability, native
MCP/LLM enforcement or production security qualification.
