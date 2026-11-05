# Spec — Request Log

The proxy-owned `ioc.proxy.v1.AuditRecord` is the prototype's evidence surface. Its wire authority
is [audit_service.proto](../../backend/api/spec/proto/ioc/proxy/v1/audit_service.proto).
The mediation-core owns PostgreSQL and migrations for local debug storage; adapters append by internal gRPC, never directly
through a database driver. HTTP audit endpoints are read-only; the separate
[settings API](audit-persistence-settings.md) controls the active persistence mode.
The HTTP BFF returns `Access-Control-Allow-Origin: *` for browser-based explorer reads and
answers `OPTIONS` preflight with `GET, OPTIONS`; it does not support browser credentials or writes.

[ADR 0043](../decisions/0043-audit-persistence-destinations-and-backend-settings.md)
and the [persistence/settings spec](audit-persistence-settings.md) define configurable internal,
CFN, dual and disabled audit destinations. The backend implements boot/runtime selection and committed CFN delivery through the published CF-owned contract. The internal
writer is used only in `INTERNAL` and `INTERNAL_AND_CFN`; `CFN`/`NONE` periods create local
evidence gaps. Record validation, capture and journal loss semantics below still apply.

The separate [metrics service](../../backend/api/spec/proto/ioc/proxy/v1/metrics_service.proto)
exposes `GET /v1/metrics` from the same mediation core BFF. Its 24-hour and 7-day windows aggregate
persisted records by applied outcome, returned disposition, upstream invocation and protocol, with
hourly or daily volume buckets. These are observed evidence counts, not a measure of all traffic
or journal health; journal drop/failure/queue counters remain runtime metrics on the writers.

## Record fields

| Field | Meaning / current availability |
|---|---|
| Audit record ID | UUID minted by the core; stable for journal retries; not the proposed CF item ID |
| Recorded at | Current core timestamp taken when mediation starts; not a durable-persistence or upstream-completion timestamp |
| Trace ID | Correlation supplied by the adapter; HTTP preserves/creates traceparent. Not unique per item |
| Activity span ID | Exact protected activity span sent to CF, paired with Trace ID. Empty for historical writers or unavailable references; never reconstructed or replaced with a proxy span |
| Mediation item ID | Optional schema field; not populated by the current core or carried by published CF request |
| Episode URN | Optional schema field for future L9 correlation; not populated by current HTTP classification |
| MAS/source/destination | References resolved by the adapter; no workspace field is required |
| Protocol/route/item kind/model | Deployment-supplied classification; not proof of semantic parsing |
| Extra | Registered metadata sent to CF, retained in the local record |
| Submitted form | Legacy field name: captured **observed message**, not the reference-only wire request sent to CF |
| Returned disposition | CF action when available; unspecified for CF failure |
| Applied outcome | Allowed, blocked, degraded or unsupported |
| Upstream invocation | Not called, attempted, completed; attempted is not proof of successful execution |
| Reason / deciding CF identity | Optional; current CF response does not supply reason or deciding-CE identity |
| Degradation reason | Static posture plus classified CF error trigger, or final local rejection/cancellation |
| Modified/injected forms | Schema slots for deferred semantics; current mediation does not populate them |

## Requirements

One logical final record is produced by the adapter lifecycle for each completed mediation. This is
**not a guarantee that every record is durably stored**. The bounded in-memory queue retries append
with the same ID and treats `AlreadyExists` as delivered. It can discard any outcome on overflow,
permanent delivery failure, shutdown or crash. Running-process drop/failure/depth metrics report
observed conditions; a crash may lose both records and unsampled metrics. ADR 0029 keeps enforcement
independent of journal availability. Stronger guarantees require a new durability/backpressure decision.

Continuous deployment qualification preserves this separation: loss of a journal-only dependency
cannot revoke an otherwise valid admission lease. Application and transport dependencies retain
their checks. Initial deployment still follows its declared startup prerequisites; ongoing journal
delivery remains asynchronous and cannot become a controller-imposed per-request gate.

### Operational guarantee

The accepted first-release profile is bounded, volatile and best effort. It guarantees that audit
delivery never delays or changes the already selected enforcement outcome; it does not guarantee
record survival until the mediation-core acknowledges persistence. The operational objective is zero
observed drops. Any increase in a drop counter is an incident and means the evidence set is known to
be incomplete. A crash can still create an unobserved gap.

All runtimes expose four fixed-label journal metrics: dropped records, delivery failures, current
queue depth and configured queue capacity. Alert when delivery failures increase in a five-minute
window, when depth remains at least 80% of capacity for five minutes, and immediately when drops
increase. Queue capacity must be no smaller than
`ceil(peak final records/second × tolerated mediation-core outage seconds × 1.25)` and must be verified
against the expected burst. The default capacity of 256 is a development default, not a production
availability claim.

There is no automatic record expiry in the mediation-core. Internal PostgreSQL retention, backup
and deletion belong to the local debug deployment. Production retention, deletion, access and any
legal-hold requirements belong to the CF-owned audit storage policy; the proxy
has no production database or UI. A durable local
outbox requires a new decision if records must survive process restart or the required mediation-core
outage window cannot fit safely in memory.

Capture is bounded and redacted. `OriginalBodyBytes`, `Truncated` and `Redacted` describe retained
evidence. When the observed body was cut before complete capture, the implementation retains
metadata only rather than risk persisting a partial secret. Empty bytes do not necessarily mean the
original message was empty. Do not claim full forensic reconstruction from truncated/redacted data.
When an allow is applied, the original is forwarded; there is no separate populated applied-form field. For block,
there is no upstream applied form. Never fabricate a CE reason, attestation or identity.

The returned CF disposition is preserved independently of the final adapter outcome. A CF `allow`
does not prove that forwarding occurred: Envoy rechecks peer binding and any configured
[generation gate](enforcement-contract.md#envoy-sidecar-generation-gate) after CF, and every adapter
can observe cancellation or teardown before invoking upstream. Those final records retain `allow`,
use `degraded` with `local_validation` or `canceled_before_upstream`, and declare `not_called`.
Cancellation before a fail-open invocation likewise uses `canceled_before_upstream`, with an
unspecified CF disposition; the final cancellation reason replaces the provisional CF-error reason.
A cancellation after invocation does not erase `attempted` evidence. Envoy continuation records an
attempt; only a transport-confirmed upstream response establishes `completed`. A router-generated
reset or timeout reply remains `attempted`, even if Envoy reports an upstream address.

Automatic setup preserves the decision-time MAS/source/destination IDs in these records. A
controller identity replacement or retirement can stop a held request through the local gate;
it cannot relabel that request or erase effects already sent upstream. The
[setup lifecycle](adapter-setup.md) changes admission, not audit delivery guarantees.

The mediation-core accepts these explicit local-stop combinations only with `degraded`, `not_called`
and an allow or unspecified disposition. An `allowed` record requires attempted/completed upstream;
`blocked` requires a CF block and no invocation; `unsupported` cannot claim an upstream invocation.
An arbitrary degradation reason cannot turn a returned allow into an accepted local-stop record.

Example semantic records (abbreviated domain values, not literal protobuf JSON):

```json
{"returned_disposition":"allow","applied_outcome":"allowed","upstream_invocation":"completed"}
{"returned_disposition":"allow","applied_outcome":"degraded","upstream_invocation":"not_called","degradation_reason":"local_validation"}
{"returned_disposition":"allow","applied_outcome":"degraded","upstream_invocation":"not_called","degradation_reason":"canceled_before_upstream"}
{"returned_disposition":"block","applied_outcome":"blocked","upstream_invocation":"not_called"}
{"returned_disposition":"unspecified","applied_outcome":"degraded","upstream_invocation":"not_called","degradation_reason":"posture=fail_closed trigger=cf_unreachable"}
```

Read records through `GET /v1/audit-records` on the mediation core BFF; gRPC also provides reads and
append. Journal writers use workload-certificate mTLS plus URI-SAN authorization by default.
The paired plaintext flags are explicit local-development exceptions. These controls authenticate
and authorize writers; they do not make an authorized writer's assertions independently true.
Per-pod admin views and a cluster operator aggregator are targets, not current query surfaces.

### Disposition filtering

`ListAuditFilters` returns domain values such as `allow`, `block` and `unspecified`. Map
`allow`/`block` to the corresponding protobuf enum names in the HTTP `disposition` query:
`GET /v1/audit-records?disposition=DISPOSITION_ACTION_ALLOW` (or `DISPOSITION_ACTION_BLOCK`).
Map `unspecified` to `GET /v1/audit-records?unspecified_disposition_only=true`; in gRPC, set
`ListAuditRecordsRequest.unspecified_disposition_only` to `true`. This selects records without a
returned CF disposition, including CF-failure evidence, independently of the applied outcome.

Omitting both selectors returns all dispositions. For compatibility, an omitted/zero
`disposition` (including explicit `DISPOSITION_ACTION_UNSPECIFIED`) continues to mean all;
a false/omitted `unspecified_disposition_only` preserves that behavior. Combining the true
selector with any nonzero `disposition` is invalid (`InvalidArgument` / HTTP 400). Other filters,
counts and pagination apply to the selected records as usual.

The PostgreSQL integration gate exercises mixed persisted allow/block/unspecified records through
both gRPC and the HTTP gateway, including filter discovery and the legacy unfiltered request.

### Audit Flows explorer

`AuditFlowService` (`audit_flow_service.proto`) is a read-only explorer of mediation-core-local
audit records grouped by the exact, nonblank `trace_id`. The UI calls the mediation core BFF
directly; it does not contact OXP or produce distributed tracing data.

- `GET /v1/audit-flows`: summaries, ordered by first recorded time descending, then ID
  descending. Pagination applies **after** grouping. Default page size is 10, maximum 100;
  `page_token` is a nonnegative offset. The UI uses 5 flows per page by default.
- `GET /v1/audit-flows/filters`: discovery options with distinct-flow counts and matching
  totals. Both endpoints accept dotted `selection` query fields for search, source agent,
  destination agent, protocol, MAS, applied outcome and returned disposition.
- `GET /v1/audit-flows/{trace_id}/detail`: summary and source/destination/protocol/route
  connection counts across every record in the flow, without capture bodies.
- `GET /v1/audit-flows/{trace_id}/audit-records`: chronological records, ordered by
  `recorded_at`, then record ID. Includes captures and shares the audit-record page contract.
  Missing flows return HTTP 404; invalid pagination or conflicting selectors return 400.

Selectors match whole flows: each selector must match at least one member, which may be a
different member for each selector. Counts and connection evidence retain all members. Search
covers record/activity identifiers, MAS, source/destination, protocol/route, item kind and
operating model, but not capture bodies. Wildcards are treated literally. Enum selectors use
protobuf names (for example `selection.outcome=APPLIED_OUTCOME_BLOCKED`); explicit
`selection.unspecified_disposition_only=true` and `selection.unspecified_outcome_only=true`
select unspecified values. A true selector combined with a nonzero corresponding enum is invalid.

Flow outcome and upstream counters use the same fully correlated sender confirmation as
metrics. A SHADi authorization counts as one decision; linked observations do not add
decisions. Duplicate, legacy or mismatched confirmations cannot change an outcome.
Outcome/disposition selectors and facets use those logical decisions. Record counts,
chronology, identifiers and raw record pages still include every immutable evidence row,
so a flow may contain eight audit records for four decisions. The record explorer labels
sender authorizations separately and shows `Execution not observed` on rows without
application evidence; only confirmed host observations claim an applied outcome.

The `/audit-flows` and `/audit-flows/:traceId` UI routes reuse the IoC Proxy card-list,
filter sheet, underline tabs, record explorer and React Flow/ELK graph layout. Record selection
opens the existing audit inspector in an 80vw sheet; full details remain available. List filters and
detail selection/tab/pagination are URL-backed. Graph evidence is independent of the loaded
record page. Summary source/destination agent sets are distinct, sorted and preserve endpoint roles;
list cards show up to two agents per role with overflow counts and full hover/focus lists.
The first source/destination fields remain available for older clients. Blocked operations and upstream invocation counts stay explicit: a connection is
an observed mediation pair, not proof that the destination received an operation.

First/last recorded times are observation bounds, not latency or completion. Nonempty span IDs
are counted distinctly, never used to deduplicate records. Missing trace IDs remain accessible
through Audit Records. No new database schema or writer rollout is required; the mediation-core
and frontend must be rebuilt for the new read endpoints.

### Future TraceItem parity

Full trace emission is deferred. When scheduled, map trace/item identity, source/destination,
protocol/route, observed capture and disposition/outcome without inventing absent fields. A final
field-by-field mapping must be checked against the adopted tracing proto; the unmerged draft is not
a current service dependency. Capture privacy and event timing must agree across both surfaces.

## Operational console logs

Audit records have a separate production destination: CFN. The proxy's Explorer/internal database
are local debug tools, not production audit storage. CFN record ingestion uses the pinned CF-owned append API and committed receipts; log output and
a selected `CFN` mode alone are not remote persistence
receipts. See [persistence settings](audit-persistence-settings.md).

The [proxy workflows](proxy-workflows.md) connect these stages to Mermaid sequence diagrams and a
recording walkthrough for the Envoy and SHADi adapters.

The Go Envoy filter and SHADi verifier use `slog` with the same format controls as Demo-CE:
`LOG_FORMAT=console|json` (default `console`), `LOG_LEVEL` (default `info`), and nonempty
`NO_COLOR` to disable console colors. Console outcomes are green for `ALLOW`, red for `DENY`,
and yellow for `DEGRADED`, `UNSUPPORTED` or `CANCELED`. Invalid format/level settings fail configuration.
These controls are independent of Envoy's native `--log-level`. Compose forwards them to the
proxy processes; Helm exposes `proxy.logging.format`, `proxy.logging.level` and
`proxy.logging.noColor`.

| Stage | Meaning |
|---|---|
| `headers.received` | A configured Envoy route was selected; logs configured identities, HTTP trace/span, carrier presence/generation, content type and effective decision deadline |
| `context.resolved` | The existing protocol parser selected an activity reference, or rejected the carrier; identifies HTTP, A2A Observe or MCP metadata provenance |
| `enforcement.start` | Shared core begins authorization with the configured failure posture |
| `cfn.request` | The validated reference-only protobuf request is sent to `GetDisposition`; includes `payload`, registered `extra` and deadline |
| `cfn.response` / `cfn.failed` | Full published protobuf response, or RPC status code, with elapsed milliseconds |
| `enforcement.authorized` | Core permission result, returned disposition, elapsed time and degradation classification; this does not assert application |
| `enforcement.applied` | Envoy returned from `Continue` or `SendLocalReply`; includes operation, local HTTP status, applied outcome and invocation state |
| `enforcement.canceled` | Stream teardown prevented a terminal callback; a late CF disposition is logged without claiming application |

Correlate activity events using the exact `trace_id`/`span_id`, MAS and source/destination
identities. Initial header events use `http_trace_id`/`http_span_id`: protocol activity may differ
from transport context. Core/application events also include `audit_record_id`.
Invalid extra metadata can be rejected before an RPC, and a connection failure may occur before
`cfn.request`; `enforcement.authorized` still reports the resulting failure classification.

Request/response logs serialize only the existing CF-owned enforcement messages, including
defaults. Header logs describe selected metadata, not all raw HTTP headers. They exclude
authorization, cookies, query strings and message bodies. RPC failures log status codes rather
than untrusted server diagnostic text. No headers or protobuf fields are added to CF submission.

`operation=continue` means Envoy released the held request to its router; it does not prove upstream
completion. A fail-open release remains `applied_outcome=degraded`, distinct from a CF allow.
An ALLOW followed by peer-validation failure or stream cancellation does not log a successful
release. The SHADi verifier logs CF exchange and authorization; these events do not claim that
the remote sender host applied or executed the decision. Operational logs are independent of the
best-effort audit journal and do not acknowledge database persistence.

To follow an Envoy demo call: locate `headers.received`, inspect `context.resolved`, compare
`cfn.request` with `cfn.response`, then check `enforcement.applied` for the actual local operation.
Use JSON output for machine filtering and console output for an interactive demonstration.

## Coverage boundary

Records describe mediated items only. No record for bypassed or sandbox-contained traffic proves
neither absence of traffic nor enforcement. Acceptance tests count upstream invocations independently
and verify expected final records with zero observed journal loss in the controlled test.

Adapter regression tests in `backend/internal/envoy` pass produced final records through the asynchronous journal and
real mediation-core append RPC into an in-memory persistence fixture. They independently count adapter
forwarding calls and cover allow, block, fail-open, fail-closed and cancellation; Envoy also covers
a changed peer and teardown after CF. This proves serialization and mediation-core acceptance without
claiming PostgreSQL persistence or live Envoy/SLIM runtime coverage. The separate
SHADi integration gate checks typed authorizations and linked replies through
the real mediation-core/PostgreSQL path with a CF contract fixture.

## Sender authorization and reply variants

`AuditRecord.observation` is an additive oneof: `authorization` (field 24) or
`response_observation` (field 25). Absence preserves the existing final-mediation
semantics above, including Envoy's upstream-invocation validation.

Optional boundary publication diagnostics use `boundary_evidence` (field 26), outside
the observation oneof. Fields 24 and 25 remain reserved for the SHADi variants above.
The Kubernetes NOA white-box profile does not enable boundary publication:
its proposed activity is application-owned. Upgrade journal readers before enabling
writers of new variants; an older Kubernetes development build used field 24 for
boundary evidence and is not wire-compatible with this contract.

An authorization record describes a completed sender authorization, **not agent
execution**. It preserves CF's returned disposition and any failure classification,
with applied outcome and upstream invocation unspecified. Its submitted form is
metadata-only: the sender verifier does not supply plaintext. The typed context
contains SHADi's evaluation ID, the separate A2A message ID, the active send
trace/span pair and authorization latency. The record's top-level trace/span pair
continues to reference the protected, published activity sent to CF.

A response observation records the sender's terminal response or error. It links
to `authorization_record_id` and repeats the evaluation/message and activity/send
identities. It includes start/completion timestamps, latency, a dedicated optional
`response_form`, and a bounded error classification. It never declares a second
CF decision or a receiver gate. new hosts repeat the received disposition and report its application in the existing
`applied_outcome`/`upstream_invocation` fields: allowed with attempted/completed
transport, blocked with no invocation, or degraded/unsupported with no invocation.
An allowed transport error remains allowed/attempted, matching Envoy semantics; a
reply does not prove successful remote business execution. Older reply-only hosts
retain unspecified application fields. Response capture uses the existing redaction and
truncation policy; it does not use submitted/modified-request fields.

The mediation-core stores these in two nullable JSONB columns, preserving historical
rows and their existing validation. Deploy the updated mediation-core before writers.
`ListAuditRecordsRequest.authorization_record_id` (field 11) selects linked replies
exactly. Decision metrics count authorizations once and use a fully matching host application
confirmation for outcome/upstream counts. Matching includes UUID, MAS/agents, activity,
protocol/route, evaluation/message/send IDs and returned disposition/degradation. A
confirmation can arrive outside the authorization time window. Duplicate confirmations
do not multiply counts; missing, mismatched or legacy reply-only evidence remains
unknown. Standalone response rows never add decisions. General audit row counts
still count observations. The Explorer labels each variant explicitly.

Only trusted mTLS-bound hosts may submit observations to the private adapter.
The host asserts the correlation; the adapter does not synchronously query the
audit database to validate that the linked authorization survived best-effort
delivery. Neither the private endpoint's acknowledgement nor a response implies
lossless delivery. The HTTP audit endpoints remain read-only.

## Activity reference compatibility

`AuditRecord.span_id` is additive protobuf field 23. It preserves the exact activity reference
supplied to mediation, including evidence for local validation failures; storing it does not
certify that an invalid reference was accepted by CF. Older writers and historical records remain
readable with an empty span. The mediation-core adds a non-null `span_id` column with an empty default
and a composite trace/span index through its existing startup migration. Deploy the mediation-core
before updated writers and the Explorer; old controllers cannot retain the new field.

`ListAuditRecordsRequest.span_id` (field 10) is an exact filter, combinable with `trace_id`.
HTTP accepts both protobuf snake_case and JSON camelCase query names. Free-text search also covers
span IDs. A span alone is not globally unique; use the pair to select an OXP activity. Multiple
audit records may share that pair, so deduplication continues to use `audit_record_id`.
