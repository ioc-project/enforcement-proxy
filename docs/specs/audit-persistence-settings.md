# Spec — Audit persistence and backend settings

**State:** Implemented in backend and frontend source — 2026-10-19, supporting
[ADR 0043](../decisions/0043-audit-persistence-destinations-and-backend-settings.md).
The [settings proto](../../backend/api/spec/proto/ioc/proxy/v1/settings_service.proto) is the
generation source. Boot configuration, runtime settings and internal writer selection are
implemented; CFN audit-ingestion gRPC remains unimplemented.

## Scope and existing seams

The four modes describe the implemented local/debug settings surface. Production uses CFN as
the audit destination and deploys no proxy-owned UI or database. The internal PostgreSQL writer,
Explorer and local history reads are debugging facilities; their existence does not make them
production storage. Current main supports no-DB boot but has no real CFN delivery client, so
production persistence remains unqualified. `vpf.2` tracks the corresponding production profile.

Control where the proxy-owned audit records are stored, including Envoy final records and
SHADi authorization/response observations. Keep enforcement calls, capture/redaction and
historical record semantics unchanged.

- [Runtime journal](../../backend/internal/auditjournal/audit_journal.go): bounded asynchronous
  adapter delivery through `AppendAuditRecord`.
- [Audit server](../../backend/internal/bff/grpc/audit.go): canonical record validation and writer.
- [Mediation-core startup](../../backend/cmd/ioc-mediation-core/main.go): PostgreSQL ownership,
  migrations and gRPC/HTTP service registration.

The new setting belongs to `ioc-mediation-core`. Adapter processes do not read independent copies
of this setting or call the database/CFN ingestion directly.

## Mode enum

Use the protobuf's `AuditPersistenceMode` directly in backend settings and validation:

| Mode | Value | Internal audit writes | CFN destination |
|---|---|---|---|
| `AUDIT_PERSISTENCE_MODE_UNSPECIFIED` | 0 | Invalid explicit choice | Invalid explicit choice |
| `AUDIT_PERSISTENCE_MODE_INTERNAL` | 1 | Enabled | Not selected |
| `AUDIT_PERSISTENCE_MODE_CFN` | 2 | Disabled | Selected; not implemented |
| `AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN` | 3 | Enabled | Selected; not implemented |
| `AUDIT_PERSISTENCE_MODE_NONE` | 4 | Disabled | Not selected |

All four concrete modes are valid choices. Do not expose independent booleans or auxiliary
configuration-source/CFN-state enums.

## Boot configuration and runtime changes

Read `AUDIT_PERSISTENCE_MODE` once at every backend boot:

```sh
AUDIT_PERSISTENCE_MODE=AUDIT_PERSISTENCE_MODE_INTERNAL
# Other values:
# AUDIT_PERSISTENCE_MODE_CFN
# AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN
# AUDIT_PERSISTENCE_MODE_NONE
```

Trim whitespace. If the value is absent or empty, use `AUDIT_PERSISTENCE_MODE_INTERNAL`.
Accept the four exact enum symbols. Unspecified, numeric, lowercase and unknown values fail
startup configuration validation instead of silently selecting a different mode.

Initialize a process-local, concurrency-safe active setting from that value. `UpdateSettings`
replaces the active setting without changing the environment. The value is held in memory;
it is not persisted in PostgreSQL or restored from a previous process. Every restart reads
the environment again. No settings migration, durable override, reset RPC, baseline field,
revision token or replica synchronization is required.

Example with the environment set to `INTERNAL` (enum symbols shortened in the table):

| Operation | Active mode | Environment value |
|---|---|---|
| Boot | `INTERNAL` | `INTERNAL` |
| Update settings to `NONE` | `NONE` | `INTERNAL` |
| Read settings | `NONE` | `INTERNAL` |
| Restart | `INTERNAL` | `INTERNAL` |

The API addresses the receiving mediation-core process. Coordinating settings across multiple
processes is outside this feature; do not claim an update synchronizes replicas.

## Settings protobuf API

The `ioc.proxy.v1.SettingsService` exposes only:

| RPC | HTTP | Behavior |
|---|---|---|
| `GetSettings` | `GET /v1/settings` | Return the active `audit_persistence_mode` |
| `UpdateSettings` | `PATCH /v1/settings` | Replace the active mode and return the updated settings |

`Settings` contains only `AuditPersistenceMode audit_persistence_mode`.
`UpdateSettingsRequest.audit_persistence_mode` has explicit presence; omission, JSON `null`,
zero/unspecified and unknown values return `INVALID_ARGUMENT` (HTTP 400) without changing the
active value. Use protobuf JSON symbolic enum strings. A valid update takes effect atomically;
concurrent valid updates use last-applied-wins semantics. Reads and updates must be race-safe.

The frontend [Settings page](../../frontend/src/pages/settings-page.tsx) groups the active mode
under the Audit store tab and opens a sheet form to update it through the generated settings client. All four concrete
modes remain selectable, with an explicit notice for pending CFN delivery. Save updates the
display only after success; errors retain the selection for retry and cancel discards edits.
The card distinguishes the active mode and each destination's behavior; the sheet previews the
selected mode separately from the current value. Shared API states cover loading/error/retry;
standard bottom-right toasts report refresh and save results.
Loading/unavailable/unsupported responses never imply a default active mode. The page explains
process-local runtime scope and restart behavior. Vite/Nginx forward `/api` on the UI origin to
the mediation-core, preserving PATCH without additional backend CORS.
There is no separate settings admin token or new authentication mechanism. The service uses the
existing deployment/transport boundary; this feature adds no CORS handling. Future CFN gRPC work will use and extend the
contract consumed by `backend/pkg/cfenforcement` once that service exists.

For a local mediation-core on port 8082:

```sh
curl --fail-with-body http://127.0.0.1:8082/v1/settings
curl --fail-with-body -X PATCH http://127.0.0.1:8082/v1/settings \
  -H 'Content-Type: application/json' \
  -d '{"auditPersistenceMode":"AUDIT_PERSISTENCE_MODE_NONE"}'
```

The update returns `settings.auditPersistenceMode` with the active value. No ENV_VAR is
rewritten, and a restart restores the configured boot mode. The backend does not automatically
load `.env` files: export the values or provide them through a container's environment.

Environment examples and deployment controls:

| Entry point | Boot configuration |
|---|---|
| [Backend sample](../../backend/.env.sample) | `AUDIT_PERSISTENCE_MODE`; DB settings can be omitted for `NONE`/`CFN` |
| [Local runtime sample](../../deployments/compose/enforcement-proxy-runtime/integration.env.sample) | Same ENV_VAR, forwarded by the runtime Compose service |
| [NOA demo sample](../../demos/docker-compose/noa/.env.example) | Same ENV_VAR, forwarded to the demo mediation-core |
| [NOA Minikube overrides](../../demos/mini-kube/noa/config/.env.sample) | Same ENV_VAR, inherited from shared demo settings and forwarded to mediation-core for both adapters |
| [Helm values](../../deployments/helm/ioc-enforcement-proxy/values.yaml) | `mediationCore.auditPersistenceMode`; optionally `postgres.enabled=false` for `NONE`/`CFN` |

Runtime settings apply to one process and do not edit Compose environment files or Helm values.
The local Compose/NOA stacks remain PostgreSQL-backed integration fixtures; selecting a no-write
mode there does not remove their PostgreSQL service or launcher database-password requirements.

## Applying the setting

At each `AppendAuditRecord`, validate the record as today and snapshot the active mode once.
Use that snapshot for the whole append. An update affects admissions starting after the update,
while an already started append can complete under its previous mode. Adapters need no restart.

- `INTERNAL`: use the existing idempotent PostgreSQL audit writer and its acknowledgement.
- `CFN`: do not write internal audit tables; the CFN integration seam is pending, as noted below.
- `INTERNAL_AND_CFN`: use the existing internal writer and select the pending CFN destination.
- `NONE`: skip both audit destinations and acknowledge deliberate suppression, not persistence.

While CFN delivery is unimplemented, a valid append under `CFN` performs no audit write and
returns the existing append response without claiming remote delivery. Under `INTERNAL_AND_CFN`,
the response retains the existing internal-write semantics. Keep the missing CFN implementation
visible in backend logs when a CFN-selected mode is activated; do not turn it into retry loops
for a service that does not exist.

A mode update does not delete old records, replay skipped data, change a disposition or gate
upstream execution. `NONE` and `CFN` disable new internal audit-record/injected-form writes,
not record validation, volatile capture, journal transport or existing historical reads.
A retry admitted later uses the then-active mode. When booting in `NONE` or `CFN`, PostgreSQL configuration, connection and migrations are not
required or attempted. Enabling `INTERNAL`/`INTERNAL_AND_CFN` initializes the database and runs
migrations before applying the new mode. A configuration/connection/migration failure returns
`UNAVAILABLE` (HTTP 503) and leaves the current mode unchanged. Internal-mode boot still requires
a working database. Historical reads initialize the database on demand and return `UNAVAILABLE`
if it cannot be opened; they do not prevent settings or suppression from working. An already
initialized connection may remain available for historical reads after switching to a no-write mode.

Helm supports `postgres.enabled=false` for `NONE`/`CFN`: the mediation-core has no database
environment/Secret dependency or PostgreSQL wait container, and readiness uses `GET /v1/settings`.
The existing Compose/NOA integration stacks still include PostgreSQL for their internal-storage
fixtures; the standalone backend can run without it.

## CFN gRPC — implementation note

Audit-ingestion gRPC on the CFN side and its concrete proxy client are **not implemented**.
Beads `hck.2` tracks the CF-owned contract agreement and `hck.3` tracks client implementation
and real persisted-record qualification. Selecting a mode does not satisfy either task.
The proxy-side interface is `cfenforcement.AuditClient` in
[backend/pkg/cfenforcement/audit.go](../../backend/pkg/cfenforcement/audit.go). Its pending
implementation has a TODO for the CFN connection and only logs that the record was not sent;
it opens no connection, logs no captured content and does not acknowledge remote persistence.
Both CFN-selected modes call this seam; `NONE` does not. Preserve the four-mode enum.
The future integration will use and extend the CFN-owned contract consumed through
`backend/pkg/cfenforcement` when that service exists. The canonical record and delivery semantics are defined below; the CF-owned service binding,
transport wiring and implementation remain pending. Do not add speculative CFN protos, capability discovery,
selectable-mode filtering, startup gates or extra ENV_VARs for that pending work.

Selecting `CFN` currently results in no audit storage; selecting `INTERNAL_AND_CFN` currently
stores only internally. Neither is evidence of CFN persistence. Do not silently enable internal
storage in `CFN`, and do not treat the existing disposition RPC as audit ingestion.

## CFN audit delivery contract — defined 2026-10-28

**Definition status:** Rafael selected the existing AuditRecord protobuf as the payload, confirmed
that application authentication is not available yet, and delegated the remaining delivery semantics.
The definition below is the proxy integration target. CF publication/adoption remains `hck.2`;
implementation and persisted-record verification remain `hck.3`. It is not a shipped CFN service.

### Payload and append operation

Use the existing `ioc.proxy.v1.AuditRecord` from
[audit_service.proto](../../backend/api/spec/proto/ioc/proxy/v1/audit_service.proto), including
its captured forms, registered metadata and authorization/response-observation variants.
Preserve the field numbers, enums, oneof and optional-field presence. Reuse the existing
`AppendAuditRecordRequest` (`record`) and `AppendAuditRecordResponse` (`audit_record_id`) shapes:
one complete record per unary append call; no batching, stream or second JSON representation.
CF publishes the fabric-owned ingestion service binding to these versioned message definitions;
the service package/endpoint becomes authoritative when published. Do not copy or hand-maintain
another AuditRecord schema. Publishing it must not expose the internal proxy BFF/read/settings API.

The producer generates `audit_record_id` once. Retries preserve the ID, timestamp and record
contents. Every SHADi response observation has its own ID and links to the authorization record
through `authorization_record_id`; CFN must accept observations arriving before their authorization.
Do not infer global ordering, upstream execution or an enforcement disposition from that link.

Schema evolution is additive and backwards compatible; never repurpose field numbers or enum
values. Pin the schema/client version and verify all current record variants in compatibility tests.
Captured content is already bounded/redacted by the proxy; forwarding preserves those flags and
never reconstructs omitted bytes. CFN validates the same record semantics, preserves optional
absence and does not invent a CF reason or deciding-component identity.

### Persistence acknowledgement and idempotency

CFN returns `OK` with the same `audit_record_id` only after its authoritative storage transaction
commits. Acceptance into a CFN memory queue is insufficient. A reply with a missing or different
ID is not a delivery receipt; the client reports it as a protocol failure and retries the same ID.

CFN enforces atomic uniqueness on `audit_record_id` across its ingestion replicas. Repeating
an identical protobuf record returns the same successful receipt without another write. Compare
message values, including presence and byte fields, rather than serialized byte order; map order
is not significant. Reusing an ID with different contents returns `INVALID_ARGUMENT` and never
overwrites the stored record. It must not return `ALREADY_EXISTS` for a conflicting payload:
the existing adapter journal treats that code as delivery success. A lost acknowledgement after
a commit is therefore safely retried. This provides idempotent storage for delivered records,
not exactly-once delivery or a guarantee that every produced record reaches CFN.

### Queue, deadlines and retries

Reuse the existing bounded in-memory adapter audit journal:

`adapter → audit queue → mediation-core AppendAuditRecord → CFN append → committed receipt`

The request path only enqueues; it never waits for CFN audit storage. The current journal's
single worker holds one record until delivery, permanent rejection or shutdown. Pending entries
remain FIFO per adapter process; there is no cross-process ordering guarantee. No second queue,
proxy database, disk outbox or external broker is added by this definition. `GetDisposition`
remains a synchronous decision call with a deadline; its reconnect/client lifecycle can be reused
for the separate CFN audit connection, but disposition lookup is not an audit queue or ingestion API.

Reuse `AUDIT_JOURNAL_QUEUE_CAPACITY` (default 256) and `AUDIT_JOURNAL_RPC_TIMEOUT` (default 2s).
The journal RPC deadline bounds mediation-core validation and the CFN append together: forward
cancellation and remaining time, and never reset the budget on the CFN hop or reconnect. The
journal worker owns retries; the CFN client makes one append attempt per journal attempt. A shared
connection may reconnect, but connection recovery does not create another unbounded retry loop.

Reuse the journal backoff: 100ms initially, doubling to a maximum of 5s, with the same record/ID.
Retry transient `UNAVAILABLE`, `DEADLINE_EXCEEDED`, `RESOURCE_EXHAUSTED`, `ABORTED`, `INTERNAL`
and `UNKNOWN` failures while the journal is running. Treat invalid records, unsupported API/schema,
permission/authentication rejection and cancellation as permanent: `INVALID_ARGUMENT`,
`UNIMPLEMENTED`, `FAILED_PRECONDITION`, `PERMISSION_DENIED`, `UNAUTHENTICATED` and `CANCELED`.
The implementation must propagate these gRPC codes through mediation-core and extend the current
journal classifier for unsupported API/schema errors; it must not retry them forever.

When the queue is full, drop the new record and increment the dropped counter. Shutdown cancels
in-flight work and counts undelivered records as dropped, following the existing journal behavior.
A crash can lose volatile records without a final metric. Report delivery failures, queue depth,
capacity and drops; no metric or console log substitutes for the committed CFN receipt. A prolonged
CFN outage may fill the queue and lose records; it never changes an already chosen allow/block.
The desired production destination for all audit records is CFN, within this explicit best-effort
transport guarantee.

### Destination modes

The following are the target semantics once the real client is implemented; the current placeholder
behavior remains described above until then.

- `INTERNAL`: preserve the local debug writer and its acknowledgement.
- `CFN`: acknowledge only after CFN commits or confirms an identical stored record. Propagate errors;
  never fall back to PostgreSQL or treat enqueue/placeholder success as persistence.
- `INTERNAL_AND_CFN`: acknowledge only after both destinations succeed or confirm the identical
  record. Preserve the same ID on partial success/retry, retry the failed destination, and do not let
  an internal duplicate mask a CFN failure. There is no distributed transaction; partial writes can
  remain if the producer stops or changes mode. Current code only logs CFN failures in this mode;
  changing that behavior and verifying idempotent retries are explicit `hck.3` implementation work.
- `NONE`: acknowledge deliberate suppression, not persistence; do not enqueue additional CFN work.

Keep one active-mode snapshot per append as today. A later retry sees the then-current mode;
changing mode does not backfill, delete or guarantee delivery to the previous destination. Keep
production fixed to `CFN`; mode changes are explicit operator actions, not automatic failover.

### Authentication and storage ownership

The initial CFN append has no application token, API key or client-authentication exchange.
Record identities are data, not authenticated caller identities. Reuse the existing CF transport
policy (TLS by default, explicit plaintext only for the local profile); this adds no new certificate
or credential rollout and does not remove the existing internal journal mTLS. Do not claim tenant
isolation or authenticated producer attribution from the record fields. Authentication is a future
contract extension, not part of this initial delivery implementation.

CFN owns storage, backups, access and retention. Initially use append-only records with no automatic
expiry introduced by the proxy. A later CFN retention policy must preserve deduplication IDs for
possible retries and define how expired records are handled. Proxy production has no database/UI;
internal storage and Explorer remain debug tools. Acknowledgement covers committed CFN storage,
not an unstated backup, replication or disaster-recovery guarantee.

### Qualification for hck.3

Verify persisted Envoy records and both SHADi variants by an independent supported CFN storage
read, not the proxy's local database. Test duplicate delivery, conflicting IDs, concurrent writers,
lost acknowledgements after commit, out-of-order response observations, CFN outage/recovery,
deadline propagation, permanent errors, queue overflow/shutdown and dual-destination partial
success. Include a non-gating enforcement check while CFN audit ingestion is unavailable. The
logging-only pending client is never sufficient evidence for these acceptance criteria.

## Implementation and acceptance

The proto lives in the backend spec tree, with no duplicate draft. Existing repository tooling
generates Go/gRPC/gateway, OpenAPI and client types. The implementation lives in
[settings](../../backend/internal/settings/), the
[settings server](../../backend/internal/bff/grpc/settings.go) and
[mediation-core startup](../../backend/cmd/ioc-mediation-core/main.go). Helm/Compose and the
NOA demo expose the boot ENV_VAR; no settings migration or CFN transport configuration is added.

Required checks for that implementation:

- Boot with absent, empty and every valid ENV_VAR; reject invalid/unspecified values.
- Read the boot mode, update to each concrete mode and read the new value without restarting.
- Restart after an update and verify that the environment determines the mode again.
- Reject invalid/missing update values without mutation; verify concurrent reads/updates with
  the Go race detector and HTTP validation tests.
- Verify internal audit writes only in `INTERNAL` and `INTERNAL_AND_CFN`, covering Envoy and
  SHADi records. Check valid no-write acknowledgements for `CFN`/`NONE`, with no endless retries
  for the unimplemented CFN integration and no claim of remote persistence.
- Verify `NONE`/`CFN` boot without `DB_HOST`, history returns 503 without DB, and failed internal
  activation leaves the previous mode intact. Helm no-DB profiles must omit PostgreSQL resources,
  Secret dependencies and wait containers.
- Verify an in-progress append keeps its snapshot, later appends use the new value, historical
  records remain readable and enforcement behavior is unchanged.
- Run protobuf format/lint/build/compatibility and generated-code checks, relevant backend
  tests/build and `make docs-beads-check`. CFN integration tests remain future work.
