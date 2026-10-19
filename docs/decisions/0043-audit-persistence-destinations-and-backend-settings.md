# 0043 — Select audit persistence destinations through backend settings

**Status:** Proposed — 2026-10-19. Backend design and draft protobuf contract only;
the runtime currently writes audit records internally.
**Would amend:** [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)'s
mandatory internal destination and [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)'s
assumption that local audit storage is always enabled. The single schema owner and
asynchronous, bounded, best-effort journal remain unchanged.
**Related:** [request log](../specs/request-log.md).
**Tracking:** `7aal` covers this design; `hfta` tracks backend implementation.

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
| `AUDIT_PERSISTENCE_MODE_CFN` | 2 | No | Selected; gRPC pending |
| `AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN` | 3 | Write | Selected; gRPC pending |
| `AUDIT_PERSISTENCE_MODE_NONE` | 4 | No | No |

The backend uses this enum for both environment parsing and settings validation.
Unspecified and unknown values are invalid; they must not silently disable persistence.

### Environment at boot, settings at runtime

At **every backend boot**, `ioc-mediation-core` reads `AUDIT_PERSISTENCE_MODE` once and uses it
as the initial active mode. If absent or empty, the default is
`AUDIT_PERSISTENCE_MODE_INTERNAL`. Invalid values fail configuration validation.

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

### CFN gRPC — not implemented

The CFN audit-ingestion gRPC service/client is not implemented. Keep its destination as a backend
integration seam and this explicit implementation note. All four modes remain valid settings;
there are no capability fields or CFN-specific activation gates in the settings API. Until the
gRPC integration exists, CFN-selected modes do not deliver data to CFN: `CFN` stores no audit
data, while `INTERNAL_AND_CFN` still writes internally. Do not report remote persistence as
successful or silently fall back to internal storage. The future integration must consume the
CFN-owned contract rather than invent a fabric proto here.

The [backend spec](../specs/audit-persistence-settings.md) and
[draft settings proto](../specs/proto/ioc/proxy/v1/settings_service.proto) define the feature.
The draft stays outside production generation until implementation, then moves to
`backend/api/spec/proto/ioc/proxy/v1/settings_service.proto` as the single source.

## Consequences

- Existing deployments keep internal storage by default.
- Settings changes take effect at runtime; restarting restores the environment-selected mode.
- The future frontend needs only the active mode and an update operation.
- Local audit/flow/metrics APIs show only internally stored history. `CFN`/`NONE` periods create
  local evidence gaps; absence of records is not proof of absence of mediated traffic.
- Settings mutations require administrative authorization; existing audit-writer identities
  and permissive read CORS do not grant that permission.
- This proposal specifies backend work. Neither the runtime feature nor CFN delivery is
  implemented by adding these documents.
