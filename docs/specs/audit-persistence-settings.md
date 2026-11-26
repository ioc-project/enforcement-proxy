# Spec — CFN audit persistence

**Decision:** [ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md).
CFN is the sole audit persistence destination. Envoy, SHADi and OpenShell adapters deliver directly through
CF's generated append client. The proxy has no audit database, journal listener, BFF, settings API,
audit query API or proxy-owned audit protobuf. This filename is retained for existing links.

## Ownership and delivery path

`adapter → bounded volatile queue → CFN AppendAuditRecord → committed receipt`

The adapter produces evidence and enqueues it through
[auditdelivery](../../backend/internal/auditdelivery/delivery.go). Its worker shares the runtime's
[CF client](../../backend/pkg/cfenforcement/client.go) and connection with `GetDisposition`.
The Go mediation core is an in-process library; there is no `ioc-mediation-core` service.

CF owns the wire schema, validation, storage, read access, backups and retention. The proxy keeps
its internal record model and [codec](../../backend/internal/auditcodec/codec.go), using CF-owned
generated protobuf types at the boundary. It does not copy CF's proto or define an ingestion HTTP
API. [Request log](request-log.md) defines the evidence and capture semantics.

## CFN gRPC — implementation note

The adopted operation is `ioc.cf.enforcement.v1.Enforcement/AppendAuditRecord`, from the same
published service as `GetDisposition`. The source now lives in `ioc-project/cognition-fabric`.
The proxy's API and CFN requirements in [go.mod](../../backend/go.mod) adopt the
`ioc-project` modules at the same pinned CF #135 revision. The
[module adoption status](enforcement-contract.md#repository-transfer-and-go-module-adoption)
records the merged revision and verified public retrieval; live qualification remains separate. The upstream
[proxy audit ingestion specification](https://github.com/ioc-project/cognition-fabric/blob/main/api/enforcement/docs/proxy-audit-ingestion.md)
describes the contract; audit validation remains in CF's `cfn/pkg/audit` package.

Send one finalized record in CF's `AppendAuditRecordRequest`. Generate each audit UUID once and
preserve its contents on retry. Response observations have separate UUIDs and retain their
authorization link; they may arrive before their authorization. Neither the link nor a persistence
receipt proves remote business execution. The client applies CF's exported validation and size
limits before transport; runtime capture limits cannot exceed the pinned CF capture limit.

## Persistence acknowledgement and retries

A successful append must return a receipt with the submitted audit ID. A missing or different ID
is a protocol failure. Unexpected `ALREADY_EXISTS` is also a protocol failure, never success.
Only the matching committed receipt establishes delivery; a lazy connection or a successful
disposition response does not.

One worker owns retries with 100 ms initial backoff, capped at 5 s. Each attempt uses one audit RPC
budget covering shared connection acquisition and append; it does not reset that budget after
connection acquisition. The CF client makes one append per queue attempt. `AUDIT_RPC_TIMEOUT`
controls this budget independently of the disposition deadline.

Retries have no total attempt or elapsed-time limit while the worker remains running.
A transiently failing record occupies the single worker until success, permanent rejection or
shutdown; later records remain queued and can cause overflow. The queue capacity bounds waiting
records, with at most one additional record in flight. It does not bound total outage duration.

Retry transient failures, including `UNAVAILABLE`, `DEADLINE_EXCEEDED`, `RESOURCE_EXHAUSTED`,
`ABORTED`, `INTERNAL` and `UNKNOWN`. Permanently invalid, unsupported or unauthorized records
(`INVALID_ARGUMENT`, `UNIMPLEMENTED`, `FAILED_PRECONDITION`, `PERMISSION_DENIED`,
`UNAUTHENTICATED`, `CANCELED`) are dropped so later records can proceed.

## Configuration and loss semantics

| Setting | Meaning | Default |
|---|---|---|
| `CF_ENFORCEMENT_ADDRESS` | Shared policy and audit endpoint; required by adapter runtime | Required |
| `CF_ENFORCEMENT_TIMEOUT` | Blocking disposition RPC deadline | `2s` |
| `CF_ENFORCEMENT_ALLOW_PLAINTEXT` | Explicit local-development transport exception | `false` |
| `CF_ENFORCEMENT_TLS_CA_FILE` | Optional CF trust-root bundle; system trust when absent | Unset |
| `CF_ENFORCEMENT_TLS_CERT_FILE` / `CF_ENFORCEMENT_TLS_KEY_FILE` | Optional paired CF client identity | Unset |
| `CF_ENFORCEMENT_TLS_SERVER_NAME` | Optional CF TLS server-name override | Endpoint host |
| `AUDIT_QUEUE_CAPACITY` | Positive maximum number of queued records | `256` |
| `AUDIT_RPC_TIMEOUT` | Positive duration for each asynchronous append attempt | `2s` |

Enqueue is nonblocking. Overflow drops the new record. Shutdown drops undelivered records, and a
crash can lose the entire queue without a final metric sample. There is no local spool, durable
outbox, database fallback or replay service. Best-effort delivery does not mean every decision
will have a stored audit record. Retries preserve record identity; they never repeat upstream
business execution.

Audit failure cannot block startup, deployment admission or a mediated request. The controller's
`AuditCFNReachable` condition is an observation of acknowledged delivery, independent of
`ProxyReady`, `Qualified` and activation leases. An idle process may have no receipt yet.
If CF's disposition RPC is unavailable, the existing static failure posture still applies to each
request; fail-closed remains the default.

Writers expose dropped records, delivery failures, queue depth/capacity and acknowledged
reachability. Envoy uses `ioc.audit_cfn_*`; see [request log](request-log.md#operational-guarantee).
The default queue size and timeout are development defaults, not an availability objective.

<a id="applying-the-setting"></a>

The former `AUDIT_PERSISTENCE_MODE`, `AUDIT_JOURNAL_*`, `BFF_*` and proxy DB settings are removed.
There is no destination selector or `SettingsService`. Production and demo packaging use the same
direct delivery path; CF/SCOPE infrastructure can still have its own databases, outside the proxy.

## Authentication and protected installation state

Policy and audit calls use the same configured CF transport and authenticated client. TLS remains
the default; supplied CF TLS credentials belong to that client. Removed journal certificates are
never converted into CFN identities. Adapter listener/peer credentials remain separate, including
SHADi's private host-to-verifier mTLS and native workload ownership checks.

The CF client accepts optional TLS file references and loads them inside the runtime, not in the
controller. Native Envoy adoption preserves owner-provided credential volumes/mount annotations.
Generated Kubernetes SHADi and reusable Docker recipes currently provide no dedicated CF TLS
credential projection input. File references alone do not install files there: owner integration
and runtime qualification are required before claiming custom CA/client-mTLS packaging. Default
TLS with system trust remains supported. This cleanup introduces no new mount selector.

Protected controller state, signer keys, generation artifacts, retirement receipts and bounded
activation leases remain required. They control installation ownership and admission; they are not
audit storage. Removing audit persistence must not weaken their durability or trust checks.

## OpenShell compatibility

The pinned CFN schema includes middleware authorization and response-observation variants
published in CFN PR #78. Conversion preserves the native middleware context, bounded/redacted
captures, local admission rejections and response-to-authorization links. Authorization keeps
application/upstream states unknown; response observations do not assert receiver execution or
add a second decision. Invalid records fail validation before append; there is no local fallback.

Controlled tests cover conversion, CF-owned validation and runtime append with committed receipts.
The opt-in OpenShell demo verifier reads persisted CFN records by native activity trace.
The [2026-11-13 NOA Minikube campaign](../../demos/mini-kube/noa/docs/validation.md)
qualified native authorization/linked-response persistence, independent execution counts
and controlled outages. The independent example-mas campaigns record
[Docker](../../demos/docker-compose/example-mas/validation.md) and
[Minikube](../../demos/mini-kube/example-mas/validation.md) identity and lifecycle evidence.
These local results do not close the release gate (`hck.2`) or production transport/package
qualification (`hck.1`, `vpf.2`). See the
[OpenShell compatibility requirement](openshell-middleware.md#cfn-audit-compatibility).

## Implementation and acceptance

CF client and delivery tests cover committed IDs, unchanged records, bounded attempts, permanent
failure, overflow, cancellation and recovery. `scripts/integration/run_integration.py services`
requires the selected contract and queue tests to pass without skips. Controller tests verify that
missing CFN receipts do not prevent activation while native ownership and lease checks remain.

Isolated adapter drivers use the published-contract CF test fixture, whose in-memory audit receiver
runs on the enforcement endpoint. Its HTTP readback exists only in the fixture. These tests retain
independent allow/block/upstream observations; they do not establish production CFN persistence.
Demo qualification reads CFN through its supported API for the run's exact IDs and content.
Live CFN/CE transport and production packaging require named runtime evidence; unit tests and
manifest rendering alone do not establish that qualification.

### Opt-in live ingestion gate

`TestCFNMiddlewareAuditLive` uses controlled records with a real, isolated CFN and its persistent
read API. Set `TEST_CFN_AUDIT_LIVE=true`, `TEST_CFN_AUDIT_ADDRESS`,
`TEST_CFN_AUDIT_HTTP_URL`, and canonical `TEST_CFN_AUDIT_MAS_ID`,
`TEST_CFN_AUDIT_SOURCE_ID`, `TEST_CFN_AUDIT_DESTINATION_ID` from the test installation.
`TEST_CFN_AUDIT_ALLOW_PLAINTEXT=true` is only for an explicit local test endpoint.
An optional `TEST_CFN_AUDIT_EVIDENCE` path stores the result and record IDs. Use fresh isolated
storage; the bounded readback checks its first 100 rows. Run only this test with
`go test -v -count=1 -run '^TestCFNMiddlewareAuditLive$' ./tests/integration/cfenforcement` from `backend/`.

The 2026-11-10 isolated run passed four unchanged middleware records, committed receipts and
an identical retry without a duplicate row. The [named evidence and host limitation](../../demos/docker-compose/noa/openshell/README.md)
record why that particular 2026-11-10 native attempt could not start. Subsequent compatible-host
native campaigns are recorded above; the earlier Landlock limitation is historical evidence,
not a statement that native CFN audit has never been qualified.
