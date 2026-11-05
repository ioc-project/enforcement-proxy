# Canonical adapter installation

This chart deploys the installation controller and optional shared mediation-core,
PostgreSQL and Explorer. The controller owns complete per-MAS Envoy/Istio or SHADi
configuration from protected canonical identity inputs and supported application
connection settings. There are no handwritten adapter route or host-list values.

Set `operator.installationID`, explicitly select `operator.workloadNamespaces`,
and supply CF/journal runtime settings. Envoy additionally requires the qualified release
bundle and existing Istio telemetry provider; native SHADi does not require either. Merge
[automatic identity values](examples/automatic-identities.values.yaml) with your
installation values. Each `operator.identities` entry creates a protected labelled
ConfigMap in the operator namespace: namespace, adapter, literal `identity`
YAML/JSON, optional `journalSecret` and `journalWriterURISAN`. IDs are supplied once;
workspace is fixed to `default`. Deployment references are exact, independent of
CFN display names. A dedicated ServiceAccount for each adopted workload protects
its binding-specific runtime API access.

For native SHADi, set the installation-wide immutable image references under
`operator.runtime`: `SHADI_HOST_IMAGE`, `SHADI_MCP_HOST_IMAGE` and
`SHADI_VERIFIER_IMAGE`. Each requires a qualified `repository@sha256:<digest>`;
the blank defaults keep bindings inactive. See the [operator guide](operator.md).

`runtime.enabled=false` installs only the controller. With runtime enabled,
`mediationCore.auditPersistenceMode` selects audit initialization; internal modes
require `postgres.enabled=true` and the existing password Secret. Journal server
TLS remains mandatory. The optional Explorer uses `frontend.enabled=true` and
same-origin `/api`. Runtime ConfigMaps contain nonsecret settings; TLS and DB
credentials remain Secret references. CF/OXP and Istio remain external.

The controller does not query or validate CFN identity membership. Supported
connections select routes from deployed application settings. Unsupported coverage
or incomplete physical qualification stays inactive. A valid binding has a
30-second gate checked through the Kubernetes API; eventual projected ConfigMap
refresh is not its validity source. See the [operator guide](operator.md).

Use immutable qualified release images. For Envoy, the Go/Wasm/Istio ABI
release manifest remains required; canonical identity generation does not replace
that qualification. `operator.image` includes the pinned `ioc-shadi-identity` helper
for SHADi generation. Helm only renders configuration; rendering alone does
not prove live CF/CE, application, trust or audit-delivery acceptance.

CFN audit forwarding uses the same protected `operator.runtime.CF_ENFORCEMENT_*` settings
as the runtimes. Set `mediationCore.auditPersistenceMode=AUDIT_PERSISTENCE_MODE_CFN` and
`postgres.enabled=false` for forwarding without local storage. PostgreSQL and Explorer are debug
tools. Manifest rendering alone does not qualify live delivery or production TLS; see the
[audit integration contract](../../../docs/specs/audit-persistence-settings.md).

## Journal credential rotation and restart

Journal trust is installation-owned and separate from the controller's component signer.
Create a new versioned Secret with the approved CA bundle and server/client leaf material;
verify the server DNS SAN, client URI SAN and validity before referencing it. Update
`journal.serverSecret` for the shared journal and each affected identity configuration's
`journalSecret`/`journalWriterURISAN` for its writer. Keep overlapping trust while changing a CA.

The controller revokes affected admissions, rolls the generated consumers and qualifies the new
physical bindings before granting another lease. Do not manually approve Pods or edit generated
adapter profiles. Recheck TLS delivery with the actual deployment; listener availability alone
is not delivery proof. Journal queues are volatile, so restarting a process may lose queued
records under the accepted best-effort audit contract. Rotation does not imply CFN ingestion.

## Component names

Default Deployments and Services use the Compose component naming pattern:
`ioc-enforcement-proxy-operator`, `ioc-enforcement-proxy-mediation-core`,
`ioc-enforcement-proxy-explorer-ui` and `ioc-enforcement-proxy-postgres`.
Optional components must be enabled. `fullnameOverride` selects the installation
prefix; long prefixes are shortened to keep operator RBAC names within limits.
Namespaces isolate installations. PVCs, ConfigMaps and installation Secrets retain
their existing release prefix. Port-forwards resolve the rendered Service names.

Changing the installation prefix recreates Deployments. Stop database/operator
writers before replacement and retain PVCs, Secrets and the release/namespace.
Older workload names are not supported.
