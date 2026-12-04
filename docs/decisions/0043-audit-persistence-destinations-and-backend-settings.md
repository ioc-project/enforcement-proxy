# 0043 — Select audit persistence destinations through backend settings

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-10-19, by Rafael Silva, with direction to implement the backend.
Implementation updated 2026-11-05: backend settings and CF-owned gRPC forwarding are implemented in source.
**Amends:** [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)'s
mandatory internal destination and [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)'s
assumption that local audit storage is always enabled. The single schema owner and
asynchronous, bounded, best-effort journal remain unchanged.
**Related:** [request log](../specs/request-log.md).
**Tracking:** `7aal` covers this design; `hfta` tracks the scoped settings/backend implementation.
**Tracking clarification — 2026-10-28:** `hck.2` owns the remaining CFN audit-persistence
contract agreement and `hck.3` its concrete delivery/qualification. Closed settings tasks
do not establish CFN storage.

> **Deployment-scope clarification — 2026-10-28, Rafael:** the Explorer UI and internal
> database/persistence are local proxy-debug facilities. Production audit records go to CFN;
> the production proxy includes no UI or database. Current settings/internal storage are
> implemented, while CFN ingestion/client and a qualified production profile remain pending
> (`hck.2`, `hck.3`, `vpf.2`). The four-mode implementation below is retained; its default
> internal mode is not the target production deployment.

**Implementation clarification — 2026-11-05:** CFN PR #54 published the ingestion service. Rafael
approved consuming CF's generated proto/client for this external boundary while retaining the
proxy-owned internal journal. Source now forwards committed receipts through the existing bounded
queue and requires both receipts in dual mode. CF owns the external schema and validation;
[the specification](../specs/audit-persistence-settings.md) links that authoritative contract.
The dated pending statements above record the original decision state; production TLS/packaging
qualification remains separate under `vpf.2`.

**Supersession clarification — 2026-11-18:** [0047](0047-cfn-only-audit-without-proxy-persistence.md)
supersedes the four modes, settings API and proxy-owned storage described below. Current code
removes those facilities and delivers directly to CFN through bounded volatile queues.
The original decision, defaults and dated implementation observations are historical.

## Context

Every current Envoy/SHADi writer sends its audit records through the internal journal RPC.
`ioc-mediation-core` validates the records and writes them to PostgreSQL. There is no setting
that disables those writes or selects a different destination.

We need four choices: internal storage, CFN, both destinations, or neither. An environment
variable must set the initial mode at backend boot. Settings must allow changing that mode
while the backend is running, through a protobuf contract the frontend can use later.

## Decision

### Four modes in one enum

Use the proxy-owned `AuditPersistenceMode` enum:

| Value | Number | Internal audit database | CFN destination |
|---|---|---|---|
| `AUDIT_PERSISTENCE_MODE_UNSPECIFIED` | 0 | Invalid explicit choice | Invalid explicit choice |
| `AUDIT_PERSISTENCE_MODE_INTERNAL` | 1 | Write | No |
| `AUDIT_PERSISTENCE_MODE_CFN` | 2 | No | Committed CFN receipt |
| `AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN` | 3 | Write | Committed CFN receipt |
| `AUDIT_PERSISTENCE_MODE_NONE` | 4 | No | No |

The backend uses this enum for both environment parsing and settings validation.
Unspecified and unknown values are invalid; they must not silently disable persistence.

### Environment at boot, settings at runtime

At **every backend boot**, `ioc-mediation-core` reads `AUDIT_PERSISTENCE_MODE` once and uses it
as the initial active mode. If absent or empty, the default is
`AUDIT_PERSISTENCE_MODE_CFN`. Invalid values fail configuration validation.

**Default amendment — 2026-11-09, Rafael:** absent or empty configuration now selects
CFN-only persistence instead of the original internal default. Explicit internal/dual modes
remain available for debug and demo profiles.

`SettingsService.GetSettings` returns the active mode. `UpdateSettings` changes it immediately
for subsequent audit records, without restarting the backend or adapters and without rewriting
the environment variable. These changes are held in process memory. On the next boot, the
backend initializes the mode from the environment again.

There is no persisted settings override, settings table, reset operation, configuration revision
or capability/state enum in this feature. Each mediation-core process owns its active setting;
this proposal adds no cross-replica settings synchronization.

### Central destination selection

Select destinations in `ioc-mediation-core`, at the existing audit-writer boundary, after record
validation. Adapters retain their existing internal journal RPC and never open a database
connection. Take one active-mode snapshot per append; an update affects later appends and does
not retarget work already started.

`INTERNAL` preserves the current PostgreSQL writer. `INTERNAL_AND_CFN` also keeps that internal
write. `CFN` and `NONE` perform no internal audit-data writes. Mode changes do not delete history,
backfill skipped records or change captured/redacted evidence. Enforcement, disposition calls
and failure posture remain independent of audit persistence.

### CFN gRPC — implementation update 2026-11-05

The original settings implementation used a logging-only seam while CF's service was unpublished.
CFN PR #54 now owns the published append API; the proxy consumes its generated client and validation
without copying a CF proto. Mediation-core reuses the CF transport/connection/timeout lifecycle.
Its existing bounded journal remains the sole retry owner and only a matching committed receipt
acknowledges CFN delivery. Dual mode requires both destinations. There is no local-storage fallback.
A CFN destination must be configured before activation, while temporary remote outages remain
asynchronous. The four-mode API has no new capability/state fields or application credentials.

The [backend spec](../specs/audit-persistence-settings.md) and
[settings proto](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/blob/81562c5a912308731f4bd421053b0088dd1b5e95/backend/api/spec/proto/ioc/proxy/v1/settings_service.proto) define the feature.
The proto is now the production generation source for Go/gRPC, HTTP gateway and frontend client types.

## Consequences

- Existing deployments keep internal storage by default.
- Settings changes take effect at runtime; restarting restores the environment-selected mode.
- The future frontend needs only the active mode and an update operation.
- Local audit/flow/metrics APIs show only internally stored history. `CFN`/`NONE` periods create
  local evidence gaps; absence of records is not proof of absence of mediated traffic.
- No separate settings admin token or CORS handling is introduced. Future CFN service work
  uses and extends the contract consumed through `backend/pkg/cfenforcement`.
- **Implementation refinement — 2026-10-19, by Rafael Silva:** `NONE`/`CFN` boot without DB
  configuration or connection. Internal modes prepare PostgreSQL before activation; failed
  activation keeps the previous mode. History reads may open the DB on demand and return
  unavailable if no DB can be used. Helm supports disabling PostgreSQL in the no-write modes.
- Backend configuration and settings are implemented in source. Actual CFN delivery remains
  unimplemented and is not implied by local backend tests.
