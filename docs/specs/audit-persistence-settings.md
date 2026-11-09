# Spec — Audit persistence and backend settings

**State:** Backend settings, internal debug storage and CFN forwarding are implemented in source.
[ADR 0043](../decisions/0043-audit-persistence-destinations-and-backend-settings.md) owns the
four-mode decision. The [settings proto](../../backend/api/spec/proto/ioc/proxy/v1/settings_service.proto)
is the settings API generation source. CF owns the external ingestion contract.

## Scope and existing seams

Production audit storage belongs to CFN. PostgreSQL, Explorer and historical read APIs in this
repository are local debug facilities. Production packaging/transport qualification remains
separate under `vpf.2`; local plaintext integration does not qualify production TLS or a CE release.

Adapters enqueue final Envoy records and SHADi authorizations/response observations to the existing
bounded [journal](../../backend/internal/auditjournal/audit_journal.go). The
[audit server](../../backend/internal/bff/grpc/audit.go) validates each record and delegates to
[settings](../../backend/internal/settings/settings.go). Only mediation-core selects destinations;
adapters neither read a separate mode setting nor write to CFN or databases directly.

OpenShell uses the same journal but its `middleware_authorization` and
`middleware_response_observation` variants are absent from the pinned CFN schema. Strict conversion
rejects them permanently; dual mode can retain only the internal copy. Select explicit `INTERNAL`
for OpenShell debug runs until `hck.2` is complete. See the
[additive contract requirement](openshell-middleware.md#cfn-audit-compatibility).

## Mode enum

Use `AuditPersistenceMode` from the settings proto, without auxiliary booleans or state enums.

| Mode | Value | Internal debug writes | CFN delivery |
|---|---|---|---|
| `AUDIT_PERSISTENCE_MODE_UNSPECIFIED` | 0 | Invalid explicit choice | Invalid explicit choice |
| `AUDIT_PERSISTENCE_MODE_INTERNAL` | 1 | Enabled | No |
| `AUDIT_PERSISTENCE_MODE_CFN` | 2 | No | Committed CFN receipt required |
| `AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN` | 3 | Enabled | Both destinations must succeed |
| `AUDIT_PERSISTENCE_MODE_NONE` | 4 | No | Deliberately suppressed |

## Boot configuration and runtime changes

Read `AUDIT_PERSISTENCE_MODE` at each boot, defaulting to `AUDIT_PERSISTENCE_MODE_CFN`.
Trim whitespace and accept only the four full enum symbols. Unknown, numeric, lowercase and
unspecified choices fail configuration validation. Runtime changes are process-local and atomic;
restarting restores the environment value. They do not rewrite env files, Helm values, other
replicas or already admitted appends.

`NONE`/`CFN` boot without PostgreSQL configuration, connection or migrations. Enabling an internal
mode prepares the lazy writer before changing the mode; failure leaves the old setting active.
A CFN-selected mode likewise requires a configured destination before activation. A temporary CFN
outage does not prevent startup or mode activation: the shared CF client connects lazily and the
journal owns retries.

## Settings protobuf API

| RPC | HTTP | Behavior |
|---|---|---|
| `GetSettings` | `GET /v1/settings` | Return the active mode |
| `UpdateSettings` | `PATCH /v1/settings` | Atomically replace it and return the updated setting |

`Settings` has only `audit_persistence_mode`. Updates require explicit presence and a valid enum;
omission, null, unspecified and unknown values return `INVALID_ARGUMENT` without changing state.
The existing deployment/transport boundary applies; no settings-specific token is introduced.

The [Settings page](../../frontend/src/pages/settings-page.tsx) uses the generated client. Its
card shows the active mode and destination selection; the sheet previews edits, saves only after
success and preserves failed selections for retry. Selection is not a remote-health receipt.
CFN modes explain best-effort delivery and possible loss during outages/restarts.
The UI proxy keeps PATCH on the same origin; no new backend CORS handling is added.

```sh
curl --fail-with-body http://127.0.0.1:8082/v1/settings
curl --fail-with-body -X PATCH http://127.0.0.1:8082/v1/settings \
  -H 'Content-Type: application/json' \
  -d '{"auditPersistenceMode":"AUDIT_PERSISTENCE_MODE_CFN"}'
```

## Applying the setting

Each append snapshots the active mode once. Internal-only writes retain their existing receipt
semantics. CFN-only appends return success only after a valid committed CFN receipt. Dual-mode
appends attempt both destinations and propagate failures; an internal duplicate cannot mask a CFN
failure. Identical retries may complete either side of a partial write. There is no distributed
transaction or automatic fallback to internal storage.

New internal debug rows retain a deterministic content fingerprint, so only identical retries
return the duplicate acknowledgement. Conflicting IDs return `INVALID_ARGUMENT`. Historical rows
without fingerprints are compared using their stored representation and PostgreSQL timestamp
precision; they are not rewritten. CFN compares the original complete record under its own contract.

`NONE` acknowledges deliberate suppression, not persistence. Mode updates apply to later admissions;
a journal retry can therefore observe a newer explicitly selected mode. Keep production fixed to
CFN through operator configuration rather than interpreting mode switching as failover.

## CFN gRPC — implementation note

CFN [PR #54](https://github.com/cisco-eti/ioc-scale-cfn-svc/pull/54) merged on 2026-11-05.
The proxy pins `github.com/cisco-eti/ioc-scale-cfn-svc` to
`v0.0.0-20261105103006-2fbeba462aac`. Its generated types/client and exported validation/limits
are consumed directly; no CFN proto, validation rules or storage model is copied into this repo.

The [CF client](../../backend/pkg/cfenforcement/audit.go) uses the same connection acquisition,
transport configuration and timeout lifecycle as `GetDisposition`. It bridges the existing internal
journal record to CF-owned generated messages by protobuf field/enum names, preserving optional
presence, maps, bytes and variants. This is an in-memory conversion, not a JSON ingestion endpoint.

## CFN audit delivery contract — defined 2026-10-28

The authoritative external contract is CF's
[proxy audit ingestion specification](https://github.com/cisco-eti/ioc-scale-cfn-svc/blob/2fbeba462aac8531b113fb8ae1e3f69d145c4ced/docs/specs/proxy-audit-ingestion.md).
The adopted service is `ioc.cf.enforcement.v1.Enforcement/AppendAuditRecord`.
The following sections describe proxy obligations, not another copy of the CF server contract.

### Payload and append operation

Send one complete finalized record in CF's generated `AppendAuditRecordRequest`. Keep the internal
`ioc.proxy.v1` journal and read/settings API private to the proxy. CF's generated definitions own the
external binding; binary identity with the internal journal is not assumed. No batching, second
queue, schema fork or public proxy append HTTP API is introduced.

Generate each record ID once and preserve its contents on retry. Response observations have their
own IDs and retain `authorization_record_id`; they may arrive before their authorization. Neither
this link nor a receipt proves remote business execution.

The pinned CF validator defines record validity and per-capture bounds. The client checks the full
protobuf request against CF's request limit; runtime capture configuration cannot exceed CF's
capture limit. The journal drops an oversized internal request before attempting transport, avoiding
an endlessly retried transport-size rejection. There is no receiver negotiation or truncation.

### Persistence acknowledgement and idempotency

A valid CFN receipt echoes the submitted record ID after committed storage. Missing or mismatched
IDs are protocol failures, retried with the original ID. An unexpected CF `ALREADY_EXISTS` is also a
protocol failure; it must not escape into the internal journal's legacy duplicate-success path.
CF-owned duplicate/conflict semantics are exercised through its supported read API in live tests.

### Queue, deadlines and retries

The path remains:

`adapter → bounded journal → mediation-core append → CFN append → committed receipt`

The adapter only enqueues. One worker and the existing volatile queue (default 256) own retries,
with 100 ms initial backoff capped at 5 s. Every attempt has one incoming journal RPC budget
(default 2 s); connection wait and CFN RPC use the remaining time, never reset it. The CF client
performs one append per journal attempt and shares connection acquisition with the existing CF client.

Preserve CF gRPC error classification through mediation-core. Retry `UNAVAILABLE`,
`DEADLINE_EXCEEDED`, `RESOURCE_EXHAUSTED`, `ABORTED`, `INTERNAL` and `UNKNOWN`. Drop permanently
invalid, unsupported or unauthorized records (`INVALID_ARGUMENT`, `UNIMPLEMENTED`,
`FAILED_PRECONDITION`, `PERMISSION_DENIED`, `UNAUTHENTICATED`, `CANCELED`) and continue the queue.
The internal journal also verifies receipt IDs.

Queue overflow drops the new record; shutdown counts undelivered records. A prolonged outage or
process crash can lose evidence. Delivery is best effort with idempotent CFN storage, not exactly-once
or durable queuing. Audit outages never change the enforcement allow/block already chosen.

### Destination modes

See the mode table and [applying the setting](#applying-the-setting). Dual-mode retries require both
receipts; CFN-only never falls back to internal storage. The four-mode API remains a debug/control
surface, with CFN as the production destination.

### Authentication and storage ownership

Mediation-core reads the existing `CF_ENFORCEMENT_ADDRESS`, `CF_ENFORCEMENT_TIMEOUT` and
`CF_ENFORCEMENT_ALLOW_PLAINTEXT` settings, through the same parser as disposition runtimes.
TLS remains the default; local CFN plaintext requires an explicit override. No application key/token
exchange is introduced, and private journal mTLS is unchanged.

The runtime Compose forwards those same settings. Helm mediation-core reuses the protected
`operator.runtime.CF_ENFORCEMENT_*` values rather than defining a second CF connection source.
Use `mediationCore.auditPersistenceMode` and optionally `postgres.enabled=false` for CFN-only.
The source backend reads process environment; it does not load `.env` files itself.

CFN owns persistence, read access, backups and retention. The proxy adds no CF database, retention
scheduler, disk spool, outbox or broker. Production transport/packaging qualification is separate.

### Qualification for hck.3

`TestCFNAuditPipelineIntegration` in the existing
[PostgreSQL integration suite](../../backend/internal/core/request/postgres/repository_integration_test.go)
requires dedicated `TEST_POSTGRES_DSN`, `TEST_CF_AUDIT_ADDRESS` and `TEST_CF_AUDIT_HTTP_URL`.
Set `TEST_CF_AUDIT_JOURNAL_ADDRESS` to a running mediation-core journal to qualify its actual
CFN-only executable; otherwise the test starts the same handler in-process.
It runs the real journal and mediation-core handler against actual CFN/PostgreSQL and reads stored
records through CFN's supported audit API. It covers the three supported Envoy/SHADi variants, optional presence and bytes,
out-of-order observations, concurrent duplicates, conflicts, lost committed receipts, permanent
rejection and both directions of partial dual writes. Setting `TEST_CF_AUDIT_CONTAINER` explicitly
opts into stopping/starting that dedicated CFN container to verify non-gating enqueue and recovery;
its published address must remain stable across stop/start. TLS/production CE qualification is not
implied by this local plaintext fixture.

## Implementation and acceptance

The NOA Envoy/SHADi Compose and Minikube demos select `INTERNAL_AND_CFN` by default. Their
mediation-core receives the same CF connection settings as the adapters. Demo
verification requires that active mode, retains existing local debug assertions and
then independently checks CFN's persisted rows for the run's exact IDs and contents.
CFN outage cases are checked after restoration; the existing journal owns retries.
Compose uses the published CFN HTTP port; Minikube forwards the selected service.
The shared verification helper consumes CFN's audit read API without defining a new
payload or querying CFN's database. Existing explicit owner mode selections remain
unchanged. Full native demo runs and production transport qualification must be
recorded separately from manifest/unit-test success.
The [native campaign results](../../demos/mini-kube/noa/docs/validation.md) record
the completed campaigns and two Minikube Envoy CF-timeout observations that Rafael
classified as performance limitations of the slow local machine, not confirmed
product defects. Persistence readback passed independently. `goak.24` is closed
on explicit owner confirmation; the original execution logs remain available.
Metadata maps must match exactly, including literal keys. CFN pagination stops when
all selected records match and enforces the deadline between pages; journal history
is ordered newest first and stops when it reaches records older than the run.

Tests belong in existing files. Relevant checks include CF client/codec/settings/journal race tests,
real CFN/PostgreSQL integration, shared Compose/Helm environment rendering, frontend settings E2E,
protobuf/frontend generation, Go build/tests and `make docs-beads-check`. Generated task views track
`hck.2` (additive OpenShell contract), `hck.3` (completed Envoy/SHADi delivery qualification) and `vpf.2` (production profile).
