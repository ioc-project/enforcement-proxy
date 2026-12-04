# 0029 — The audit journal is an RPC to `ioc-mediation-core`, not a shared database

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-09-07. **Security boundary implemented 2026-09-11:**
`AppendAuditRecord` uses mutual TLS workload certificates and controller-side
authorization on the caller URI SAN; plaintext is available only through paired,
explicit local-development flags and is never the default. **Retained unchanged by
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md).** It was originally the
precondition of [0028](0028-rust-is-the-data-plane-language.md)'s Rust/Go split; its single-schema-owner
argument applies equally to the Go data plane. Extends the proxy's **own** `ioc.proxy.v1` surface, described in
[`../specs/request-log.md`](../specs/request-log.md); **touches neither CF contract**. Shapes
`-06w.1` (AuditRecord v1), which
[0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) put on the critical path.

**Supersession clarification — 2026-11-18:** [0047](0047-cfn-only-audit-without-proxy-persistence.md)
supersedes this proxy-owned journal RPC, audit schema and dedicated service. Current adapters
append directly to CFN through its published contract; the proxy service, database and query APIs
have been removed. The original decision and its dated implementation notes are preserved below.

## Context

**Naming update — 2026-10-12:** the executable, image and deployment component are
named `ioc-mediation-core`. This naming change preserves the journal/schema/BFF
responsibilities and the decision recorded here.

`ioc-mediation-core` already exists. It owns the audit schema, serves `ioc.proxy.v1` over gRPC
plus an HTTP gateway, runs the migration, and was **read-only at the time this decision was proposed**. The current implementation
accepts internal gRPC appends; HTTP remains read-only.

[0028](0028-rust-is-the-data-plane-language.md) formerly put the mediation core and all three adapters
in Rust while leaving the BFF and the schema in Go. Taken naively, that would have meant the Rust
data path opened its own Postgres connection and wrote the audit table directly. The cost was not the driver;
it is that **the schema acquires a second owner**. Two migration paths, two field mappings, and a
live risk that the record the adapter writes and the record the console reads disagree about the same
event.

[`../specs/request-log.md`](../specs/request-log.md) states the requirement from the other
direction: the local record and the `TraceItem` emitted over the Tracing contract *"must not
disagree."* One schema owner is how that is achieved rather than hoped for — and since
[0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) made the audit record the
December prototype's **only** evidence surface, a disagreement between writer and reader is not a
data-quality nuisance. It is the difference between a demonstrated `block` and an unfalsifiable
claim.

There is a second reason to place this seam deliberately. The draft HTTP mediation core wrote the
record **twice** on the live path — a create before the CF submit and an update after, plus a third
write on upstream completion. That is two to three database round trips sitting on a live agent
conversation, which enlarges `-bpj` for no evidentiary gain: nothing reads the intermediate state.

## Decision

**The mediation core journals over gRPC to `ioc-mediation-core`.** `ioc.proxy.v1` becomes
**write-capable** — an append-only record-write RPC beside the existing read surface — and
`ioc-mediation-core` remains the **single owner** of the audit schema and of its migrations. No
mediation adapter, in any language, opens a database connection.

Two properties the RPC must have, because both follow from decisions already taken rather than from
preference:

- **It never gates the apply.** [0020](0020-fail-closed-is-the-default-posture.md)'s posture and
  [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md) step 5 both require the record to
  stay off the live path. The write is asynchronous, buffered and **bounded**, and when the buffer
  fills the drop is counted and surfaced as a metric rather than lost silently.
- **It carries the whole record in one call.** One record per mediated item, written once after the
  disposition is applied — not a create-then-update pair. The evidentiary requirement is on the
  *final* record: that a `block` shows the upstream was never called, and that a degraded outcome
  names which trigger fired rather than attributing it to a CE
  ([0012](0012-the-proxy-only-applies-it-never-decides-locally.md),
  [0020](0020-fail-closed-is-the-default-posture.md)). Intermediate states satisfy nothing and cost a
  round trip.

## Consequences

- **No data-plane implementation needs a database driver.** This was the larger half of what
  [0028](0028-rust-is-the-data-plane-language.md)'s former language split would otherwise have cost;
  under [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md), it remains the
  single-schema-owner rule for every Go adapter.
- **The seam is right for every flavor, not only the Rust ones.** The interceptor SDK (`-ifh`, priced
  per language by [0007](0007-deployment-flavors.md)) and the deferred Cilium adapter get the same
  journal without either of them owning a schema. So does the Go Envoy adapter selected by [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md).
- **`-06w.1` gains a constraint.** AuditRecord v1 now has a **wire form** as well as a table shape,
  and the two must be defined together. Its `TraceItem`-parity requirement stays what
  [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) made it — forward-looking
  design, shaped now so parity is non-breaking when tracing is scheduled, rather than December work.
- **The live path loses two database round trips.** A single asynchronous write partially answers
  `-bpj` in the same way [0010](0010-slim-mediation-endpoint-flavor.md) partially answered it on
  buffering: it removes a cost rather than measuring the remainder. What is left on the live path is
  the CF round trip, which is the budget `-2my.6` still owes a number for.
- **Delivery is best effort, for both allow and block.** Final records queue in volatile memory.
  A crash before durable controller persistence can lose either outcome; producing a block record
  alongside a denial does not make it durable. Overflow, permanent delivery failure and shutdown
  also discard records. Retry uses the same audit ID and treats `AlreadyExists` as delivered.
  This is idempotent persistence on delivery, not exactly-once durable delivery. Running-process
  metrics count detected drops; a crash cannot guarantee that its losses are counted or scraped.
  **Correction 2026-09-17:** the previous assertion that a block was unaffected by the crash window
  was false. Durable buffering or enforcement backpressure requires a new decision.
- **A write path needs an authorization story that a read-only BFF never did.** Which identities may
  append a record, and what stops a workload forging one, is **mTLS with workload identity plus
  controller-side allow-list authorization.** The controller verifies a client certificate against its
  configured journal CA, then permits `AppendAuditRecord` only when the leaf certificate contains a
  URI SAN listed in `BFF_GRPC_AUDIT_WRITER_IDENTITIES`; a valid but unlisted certificate is denied.
  The sidecar presents its own certificate and verifies the controller certificate against
  `AUDIT_JOURNAL_TLS_CA_FILE`. The private RPC has no plaintext default. The paired
  `BFF_GRPC_ALLOW_INSECURE_LOCAL=true` and `AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL=true` settings exist
  only to keep the local Compose demo usable and must be explicit on both ends. This separates
  certificate proof (the workload's identity) from authorization (which workload identities may
  append evidence), so a different trusted workload cannot forge an audit record.
- **This is our own contract, not CF's, and the invariant holds.** `ioc.proxy.v1` is the proxy's
  internal surface; both CF contracts are untouched. Still **two outbound contracts, both to CF**,
  and nothing inbound but the `Disposition` and the `IngestAck`
  ([0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md),
  [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)). The internal gRPC
  boundaries this adds are proxy-owned and are **not** fabric contracts.

## Operational profile — accepted 2026-09-22

The first release keeps the volatile, bounded, best-effort journal. It does not add a local
persistent outbox and does not put audit delivery or backpressure on the enforcement path. The
operational objective is **zero observed dropped records**; any increase in the drop counter is an
incident and an evidence gap, not an accepted steady-state loss budget. This objective is measurable
but is not a durability guarantee: a process or host crash can lose queued and in-flight records
without incrementing a metric.

Every adapter exposes the configured queue capacity together with depth, detected drops and delivery
failures. Operators warn on any delivery failures during a five-minute window and on depth at or
above 80% of capacity for five minutes. Any detected drop pages immediately. Size capacity to at
least `ceil(peak final records/second × tolerated controller outage seconds × 1.25)`, then verify it
under the deployment's expected burst. If the required outage window cannot fit in bounded memory,
or if evidence must survive process restart, the deployment requires a separately accepted durable
outbox design.

The application performs no automatic PostgreSQL expiry. Retention, backup, deletion and legal hold
remain deployment-owned data-lifecycle policy; a production deployment must state them before it is
qualified. The proxy continues to bound and redact captured content independently of retention.
