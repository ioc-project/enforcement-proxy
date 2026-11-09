# Helm adapter setup

<!-- kind: source -->

Updated 2026-10-30. The chart installs the canonical identity controller and optional shared
mediation-core, PostgreSQL and Explorer UI. It no longer renders a manually configured Envoy
proxy or SHADi verifier. [Automatic setup](adapter-setup.md) owns the reconciliation contract;
Beads `lqyw` tracks live acceptance of the rebuilt integrations separately from offline tests.

## Identity and installation inputs

`operator.enabled=true` is the default. Set `operator.installationID`, explicit
`operator.workloadNamespaces`, qualified component images and `operator.runtime` policy.
Provide protected identity ConfigMaps through `operator.identities` or create them separately
with the required label and schema. Each identity configuration selects its adapter with
`adapter: envoy|shadi`, canonical MAS/member IDs and exact Kubernetes workload references.
There is no global adapter selector or manual `envoyConfig`, `sidecarSpec` or `shadi.config` input.
The [identity example](../../deployments/helm/ioc-enforcement-proxy/examples/automatic-identities.values.yaml)
and [operator guide](../../deployments/helm/ioc-enforcement-proxy/operator.md) define the inputs.

```yaml
runtime:
  enabled: false
operator:
  enabled: true
  installationID: production-agents
  workloadNamespaces: [agents]
  runtime:
    CF_ENFORCEMENT_ADDRESS: cf.example.org:443
    CF_ENFORCEMENT_ALLOW_PLAINTEXT: "false"
```

The example above is installation policy, not a complete identity or trust configuration.
Envoy adoption additionally requires the qualified ABI/artifact bundle and Istio integration.
Native SHADi does not require Istio or an Envoy artifact bundle. Its supported application/IPC
integration and trusted host images must be available. The controller generates host registries,
routes, credentials, verifier resources and runtime gates from the scoped deployment.

## Shared services and trust

`runtime.enabled=false` installs only controller resources. With shared services enabled,
`postgres.enabled` controls local debug persistence and `frontend.enabled` controls the UI.
CF and OXP remain external. The chart does not provision their identities, policies or credentials.
Audit mode selection follows [audit persistence](audit-persistence-settings.md). CFN is the default
and requires a configured CF destination; forwarding uses the published CF-owned ingestion client.
A production installation must also disable debug PostgreSQL and the UI. Mode selection alone
does not establish production transport/profile qualification (`vpf.2`).

Platform RBAC is limited to explicit namespaces. Applications do not receive controller credentials
or signer keys. Trusted runtime consumers receive only their generated identity and read-only
configuration, plus narrowly scoped access to their own admission state where required. CF uses
TLS by default; development plaintext is an explicit policy choice. External journal trust and
writer authorization remain installation inputs, distinct from generated component credentials.

## Reconciliation and packaging

The controller discovers Deployments, Services, EndpointSlices and actual Pods. It stages immutable
adapter artifacts, propagates IDs, rolls affected components and qualifies physical bindings before
admission. Updates, removals, credential rotation and lost observation revoke or expire affected
admissions. No manually approved or static-profile deployment fallback is installed by the chart.
Unsupported routes remain inactive with explicit coverage status.

OCI release preparation applies published image digests, including the operator and SHADi verifier,
and records them in release metadata. On main, each native AMD64/ARM64 build exports an OCI
archive with revision labels, SBOM and provenance using the same builder and runtime stage.
The gated publisher downloads only current-run artifacts, validates all ten image pairs before
registry writes, copies their manifests and attestations unchanged, and combines them by digest.
Publication does not rebuild images, import compiler caches or execute target code through QEMU.
These checks establish artifact promotion; a hosted CI run remains necessary to qualify the
complete release path.

Local Minikube helpers build/load the selected compatible
images and install the same controller chart with owner-provided values. Offline Helm rendering
and unit tests validate packaging and reconciliation behavior; live traffic and lifecycle evidence
for both adapters remain separate acceptance requirements.
