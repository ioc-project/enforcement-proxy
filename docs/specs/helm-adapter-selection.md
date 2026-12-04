# Helm adapter setup

<!-- kind: source -->

Updated 2026-11-18. The chart installs the canonical identity controller, which generates
adapter resources. CFN owns audit persistence; the chart has no mediation-core or database.
Manually configured adapter resources are not rendered. [Automatic setup](adapter-setup.md) owns the reconciliation contract;
Beads `lqyw` tracks live acceptance of the rebuilt integrations separately from offline tests.

## Identity and installation inputs

`operator.enabled=true` is the default. Set `operator.installationID`, explicit
`operator.workloadNamespaces`, qualified component images and `operator.runtime` policy.
Provide protected identity ConfigMaps through `operator.identities` or create them separately
with the required label and schema. Each identity configuration selects its adapter with
`adapter: envoy|openshell`, canonical MAS/member IDs and exact Kubernetes workload references.
There is no global adapter selector or manual `envoyConfig` or `sidecarSpec` input. Removed `adapter: shadi` and non-default SHADi-specific settings fail explicitly, without fallback.
For upgrades using `--reuse-values`, the chart discards only the previous defaults:
`SHADI_IDENTITY_BINARY=/usr/local/bin/ioc-shadi-identity` and empty `SHADI_HOST_IMAGE`,
`SHADI_MCP_HOST_IMAGE`, and `SHADI_VERIFIER_IMAGE`. These keys are not emitted into
the runtime ConfigMap; ignoring inherited defaults does not restore SHADi support.
The [identity example](../../deployments/helm/ioc-enforcement-proxy/examples/automatic-identities.values.yaml)
and [operator guide](../../deployments/helm/ioc-enforcement-proxy/operator.md) define the inputs.
The [generic setup CLI](../../cli/README.md) can merge canonical identities and owner-provided
values into its bundled chart, target an explicit existing cluster or Minikube profile, and wait
for current workload bindings and runtime grants. It uses published images without a source
checkout; application workloads and adapter prerequisites remain owner inputs.

```yaml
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
Native OpenShell additionally requires `openshell.enabled`, a compatible containerd
cluster, Agent Sandbox, qualified CNI enforcement and pinned native runtime/client
images. The operator generates gateway/middleware resources and binds actual native
sandbox identities. The [operator guide](../../deployments/helm/ioc-enforcement-proxy/operator.md)
defines its readiness, trust and retirement requirements. OpenShell custom CF TLS
files can be projected from `operator.runtime.OPENSHELL_CF_TLS_SECRET`; that
Secret remains separate from gateway and middleware trust.

## External services and trust

CF and SCOPE remain external to this proxy chart. The chart does not provision their identities, policies, credentials
or databases. Adapters deliver audit records directly through CF's published append operation,
sharing the configured CF client and transport with dispositions. See
[CFN audit persistence](audit-persistence-settings.md) and
[ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md).
No audit destination mode, proxy BFF/settings service or local database is installed. Production
transport/profile qualification remains separate (`vpf.2`).
The generic CLI may provision CF/SCOPE through a separate bundled platform chart and manage an
optional CE. Those resources and their databases belong to the platform/CE, not this proxy chart.

Platform RBAC is limited to explicit namespaces. Applications do not receive controller credentials
or signer keys. Trusted runtime consumers receive only their generated identity and read-only
configuration, plus narrowly scoped access to their own admission state where required. CF uses
TLS by default; development plaintext is an explicit policy choice. Supplied CF transport trust
and identity remain distinct from generated adapter listener/peer credentials. Audit receipts are
observations and never a prerequisite for startup or activation.

The shared CF client supports optional TLS file references. Envoy adoption preserves existing
owner credential mounts. Custom CA/client-mTLS files need owner integration and live qualification. File references
alone do not qualify that packaging. Default system-trust TLS remains available.

## Reconciliation and packaging

The controller discovers Deployments, Services, EndpointSlices and actual Pods. It stages immutable
adapter artifacts, propagates IDs, rolls affected components and qualifies physical bindings before
admission. Updates, removals, credential rotation and lost observation revoke or expire affected
admissions. No manually approved or static-profile deployment fallback is installed by the chart.
Unsupported routes remain inactive with explicit coverage status.

OCI release preparation applies published image digests, including the operator and OpenShell middleware,
and records them in release metadata. Proxy-owned repositories follow
`ghcr.io/ioc-project/ioc-<component>` as listed in the
[image catalogue](../../deployments/images.md#published-repository-migration);
external component repositories and explicit owner overrides retain their identity.
Each native AMD64/ARM64 build
exports an OCI archive with revision labels, SBOM and provenance using the same builder and runtime stage.
The gated publisher downloads only current-run artifacts, validates the expected image pairs before
registry writes, copies their manifests and attestations unchanged, and combines them by digest.
Publication does not rebuild images, import compiler caches or execute target code through QEMU.
These checks establish artifact promotion; a hosted CI run remains necessary to qualify the
complete release path. Public modules need no Vault token; main publication and explicit
manual previews remain fully gated. See [CI availability](../../scripts/README.md#ci-availability).

Local Minikube helpers build/load the selected compatible
images and install the same controller chart with owner-provided values. Offline Helm rendering
and unit tests validate packaging and reconciliation behavior; live traffic and lifecycle evidence
for each adapter remain separate acceptance requirements.
