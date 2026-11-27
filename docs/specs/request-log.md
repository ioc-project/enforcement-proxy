# Spec — Request Log

CF owns `ioc.cf.enforcement.v1.AuditRecord` and the published `AppendAuditRecord` operation.
Adapters produce [internal records](../../backend/internal/core/request/types.go) and use
[CF-owned generated messages](../../backend/internal/auditcodec/codec.go) for direct delivery.
[ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md) and the
[CFN persistence specification](audit-persistence-settings.md) define the sole destination,
committed receipts, transport and volatile queue. The proxy has no audit database, BFF,
settings, audit queries or proxy-owned audit protobufs.

## Record fields

| Field | Meaning / current availability |
|---|---|
| Audit record ID | UUID minted by the core for decisions, by the trusted SHADi host for its response observations, or by OpenShell middleware for its response observations; stable for delivery retries |
| Recorded at | Core timestamp when authorization/mediation starts; response observations use their completion time (host-supplied for SHADi). Never a durable-persistence timestamp |
| Trace ID | Correlation supplied by the adapter; HTTP preserves the original carrier, uses the trusted Istio bridge when enabled, or generates context in legacy chains. Not unique per item |
| Activity span ID | Exact protected activity span sent to CF, paired with Trace ID. Empty for historical writers or unavailable references; never reconstructed or replaced with a proxy span |
| Mediation item ID | Optional schema field; not populated by the current core or carried by published CF request |
| Episode URN | Optional schema field for future L9 correlation; not populated by current HTTP classification |
| MAS/source/destination | References resolved by the adapter; no workspace field is required |
| Protocol/route/item kind/model | Deployment-supplied classification; not proof of semantic parsing |
| Extra | Registered metadata sent to CF, retained in the audit record |
| Submitted form | Legacy field name: captured **observed message**, not the reference-only wire request sent to CF |
| Returned disposition | CF action when available; unspecified for CF failure |
| Applied outcome | Allowed, blocked, degraded or unsupported for final mediation and host application observations; unspecified for authorization and OpenShell response observations |
| Upstream invocation | Not called, attempted, completed for final mediation and host application observations; unspecified for authorization and OpenShell response observations. Attempted is not proof of successful execution |
| Reason / deciding CF identity | Optional; current CF response does not supply reason or deciding-CE identity |
| Degradation reason | Static posture plus classified CF error trigger, or final local rejection/cancellation |
| Modified/injected forms | Schema slots for deferred semantics; current mediation does not populate them |

## Requirements

One logical final record is produced by the adapter lifecycle for each completed mediation. This is
**not a guarantee that every record is durably stored**. The bounded in-memory queue retries append
with the same ID. Delivery requires a matching committed CFN receipt; `AlreadyExists` is not success. It can discard any outcome on overflow,
permanent delivery failure, shutdown or crash. Running-process drop/failure/depth metrics report
observed conditions; a crash may lose both records and unsampled metrics. ADR 0047 keeps enforcement
independent of CFN audit availability. Stronger guarantees require a new durability/backpressure decision.

Continuous deployment qualification preserves this separation. Missing CFN audit receipts cannot
revoke an otherwise valid admission lease. Native application and transport ownership dependencies
retain their checks. `AuditCFNReachable` is observation only and does not gate `Qualified` or startup.

### Operational guarantee

The accepted first-release profile is bounded, volatile and best effort. It guarantees that audit
delivery never delays or changes the already selected enforcement outcome; it does not guarantee
record survival until CFN acknowledges committed persistence. The operational objective is zero
observed drops. Any increase in a drop counter is an incident and means the evidence set is known to
be incomplete. A crash can still create an unobserved gap.

Delivery tracks dropped records, delivery failures, current
queue depth, configured queue capacity and acknowledged reachability. Envoy names these `ioc.audit_cfn_dropped_total`,
`ioc.audit_cfn_delivery_failures_total`, `ioc.audit_cfn_queue_depth`,
`ioc.audit_cfn_queue_capacity` and `ioc.audit_cfn_reachable`. SHADi exports the corresponding
`ioc_audit_cfn_*` names on its private metrics endpoint. OpenShell logs drops and delivery failures;
its queue state is process-local. Alert when delivery failures increase in a five-minute
window, when depth remains at least 80% of capacity for five minutes, and immediately when drops
increase. Queue capacity must be no smaller than
`ceil(peak final records/second × tolerated CFN audit outage seconds × 1.25)` and must be verified
against the expected burst. The default capacity of 256 is a development default, not a production
availability claim.

Retention, deletion, backups, access and any legal-hold requirements belong to CF-owned audit
storage policy. The proxy retains only its bounded volatile queue. A durable local outbox would
require a new decision; it is absent from the current implementation.

Capture is bounded and redacted. `OriginalBodyBytes`, `Truncated` and `Redacted` describe retained
evidence. When the observed body was cut before complete capture, the implementation retains
metadata only rather than risk persisting a partial secret. Empty bytes do not necessarily mean the
original message was empty. Do not claim full forensic reconstruction from truncated/redacted data.
When an allow is applied, the original is forwarded; there is no separate populated applied-form field. For block,
there is no upstream applied form. Never fabricate a CE reason, attestation or identity.

For Envoy final mediation, the returned CF disposition is preserved independently of the final adapter outcome. A CF `allow`
does not prove that forwarding occurred: Envoy rechecks peer binding and any configured
[generation gate](enforcement-contract.md#envoy-sidecar-generation-gate) after CF, and can
observe cancellation or teardown before invoking upstream. Those final records retain `allow`,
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

Record validation accepts these explicit local-stop combinations only with `degraded`, `not_called`
and an allow or unspecified disposition. An `allowed` record requires attempted/completed upstream;
`blocked` requires a CF block and no invocation; `unsupported` cannot claim an upstream invocation.
An arbitrary degradation reason cannot turn a returned allow into an accepted local-stop record.
Authorization and response-observation variants have the separate semantics below.

The opt-in Envoy A2A JSON gate adds a second **final mediation** record for proposed
response delivery ([ADR 0050](../decisions/0050-envoy-a2a-json-response-delivery.md)).
Its fresh span belongs to the original trace; source/destination are reversed.
`boundary_evidence.phase=response_delivery` and `upstream_semantics=response_delivery`
make the invocation meaning explicit: BLOCK is `not_called`, and an encoder ALLOW is
`attempted`, without claiming the receiving agent consumed the content. The original
request record separately retains the actual specialist's invocation/completion.
`request_audit_record_id`, `request_span_id` and `request_upstream_invocation` in boundary
evidence link that execution to the held delivery. A blocked delivery must not overwrite
the original completed execution or encode the invalid combination BLOCK + completed.
No new CFN record variant or field is required.
For [SHADi post-CF gate rejection](shadi-verifier.md#authorization-api), the authorization
record retains the returned ALLOW and `activation_expired_or_replaced`, with application
outcome and upstream invocation unspecified even though the verifier denies the send.

Example semantic records (abbreviated domain values, not literal protobuf JSON):

```json
{"returned_disposition":"allow","applied_outcome":"allowed","upstream_invocation":"completed"}
{"returned_disposition":"allow","applied_outcome":"degraded","upstream_invocation":"not_called","degradation_reason":"local_validation"}
{"returned_disposition":"allow","applied_outcome":"degraded","upstream_invocation":"not_called","degradation_reason":"canceled_before_upstream"}
{"returned_disposition":"block","applied_outcome":"blocked","upstream_invocation":"not_called"}
{"returned_disposition":"unspecified","applied_outcome":"degraded","upstream_invocation":"not_called","degradation_reason":"posture=fail_closed trigger=cf_unreachable"}
```

<a id="audit-flows-explorer"></a>

### Audit access

Read persisted evidence through CFN's supported APIs and access policy. The proxy does not expose
historical records, disposition filters, flow grouping or evidence-count query services. Correlate
with exact audit UUIDs and trace/span pairs, preserving the difference between authorizations and
linked application observations. Adapter listener authentication binds writers; it does not make
an authorized writer's assertions independently true.

### Future TraceItem parity

Full trace emission is deferred. When scheduled, map trace/item identity, source/destination,
protocol/route, observed capture and disposition/outcome without inventing absent fields. A final
field-by-field mapping must be checked against the adopted tracing proto; the unmerged draft is not
a current service dependency. Capture privacy and event timing must agree across both surfaces.

## Operational console logs

Audit records are delivered to CFN asynchronously. Operational logs are process observations;
printing an event does not acknowledge durable persistence. See [CFN delivery](audit-persistence-settings.md).

The [proxy workflows](proxy-workflows.md) connect these stages to Mermaid sequence diagrams and a
recording walkthrough for the Envoy and SHADi adapters.

The Go Envoy filter and SHADi verifier use `slog` with the same format controls as Demo-CE:
`LOG_FORMAT=console|json` (default `console`), `LOG_LEVEL` (default `info`), and nonempty
`NO_COLOR` to disable console colors. Console outcomes are green for `ALLOW`, red for `DENY`,
and yellow for `DEGRADED`, `UNSUPPORTED` or `CANCELED`. Invalid format/level settings fail configuration.
These controls are independent of Envoy's native `--log-level`. Compose forwards them to the
proxy processes. The controller chart uses `operator.runtime.LOG_FORMAT` and
`operator.runtime.LOG_LEVEL`; the former `proxy.logging.*` values are removed.
Generated SHADi/OpenShell runtime environments do not project `NO_COLOR` from that map;
do not assume every adapter packaging path forwards every process setting.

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
best-effort audit queue and do not acknowledge CFN persistence.

To follow an Envoy demo call: locate `headers.received`, inspect `context.resolved`, compare
`cfn.request` with `cfn.response`, then check `enforcement.applied` for the actual local operation.
Use JSON output for machine filtering and console output for an interactive demonstration.

## Coverage boundary

Records describe mediated items only. No record for bypassed or sandbox-contained traffic proves
neither absence of traffic nor enforcement. Acceptance tests count upstream invocations independently
and verify expected final records with zero observed delivery loss in the controlled test.

Adapter regressions independently count forwarding and cover allow, block, fail-open, fail-closed,
cancellation and changed peers. CF client/codec/delivery tests cover CF-owned serialization,
committed receipts and bounded retry/loss behavior. Isolated Envoy/SHADi drivers use a CF contract
fixture on the shared enforcement endpoint, with independent upstream counters and CFN record
readback. Its in-memory receiver does not establish production CFN storage or secure live-service
qualification. Named demo campaigns must separately verify the run's records through CFN.

## Sender authorization and reply variants

`AuditRecord.observation` is an additive oneof with SHADi `authorization` (field 24) and
`response_observation` (field 25), and OpenShell `middleware_authorization` (field 27) and
`middleware_response_observation` (field 28). Absence preserves the existing final-mediation
semantics above, including Envoy's upstream-invocation validation.

Optional boundary publication diagnostics use `boundary_evidence` (field 26), outside
the observation oneof. Fields 24 and 25 remain reserved for the SHADi variants above.
The Kubernetes NOA white-box profile does not enable boundary publication:
its proposed activity is application-owned. CF owns compatibility and validation for the pinned
wire schema; do not reinterpret an unknown variant as a supported observation.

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
CF decision or a receiver gate. New hosts repeat the received disposition and report its application in the existing
`applied_outcome`/`upstream_invocation` fields: allowed with attempted/completed
transport, blocked with no invocation, or degraded/unsupported with no invocation.
An allowed transport error remains allowed/attempted, matching Envoy semantics; a
reply does not prove successful remote business execution. Older reply-only hosts
retain unspecified application fields. Response capture uses the existing redaction and
truncation policy; it does not use submitted/modified-request fields.

CFN stores these through its published append contract. Authorizations and response observations
retain separate IDs; only a fully correlated host observation establishes reported application.
A duplicate, missing or mismatched confirmation must not be interpreted as another decision or
proof of execution. Correlation includes the authorization UUID, identities, activity and send IDs,
evaluation/message IDs, disposition and failure classification.

Only trusted mTLS-bound hosts may submit observations to the private adapter.
The host asserts the correlation; the adapter does not synchronously query the
storage service to validate that the linked authorization survived best-effort
delivery. Neither the private endpoint's acknowledgement nor a response implies
lossless delivery.

### OpenShell middleware variants

Middleware authorization retains the authenticated gateway/sandbox/request context, evaluation ID,
activity reference when available and bounded request capture. Local admission rejection can have
no activity reference or CF call. Applied outcome and upstream invocation remain unspecified.
A middleware response observation has its own audit ID and links to the authorization; it records
HTTP status, terminal event and whether the bounded response body was observed and stream-complete.
It does not establish application execution or client delivery. See the
[OpenShell audit contract](openshell-middleware.md#cfn-audit-compatibility) for authentication,
correlation, capture limits and named native readback evidence.

## Activity reference compatibility

`AuditRecord.span_id` is additive protobuf field 23. It preserves the exact activity reference
supplied to mediation, including evidence for local validation failures; storing it does not
certify that an invalid reference was accepted by CF. Older writers and historical records remain
readable with an empty span if accepted by the pinned CF contract. A span alone is not globally
unique; use the trace/span pair to select an SCOPE activity. Multiple audit records may share that
pair, so deduplication continues to use `audit_record_id`. No proxy read filter or local migration
is part of this field's delivery.
