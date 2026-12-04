# 0047 — CFN-only audit without proxy persistence

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-11-09, by Rafael Silva.
**Supersedes:** [0043](0043-audit-persistence-destinations-and-backend-settings.md)'s destination
modes, settings API and internal audit storage; [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)'s
proxy-owned journal RPC, dedicated mediation-core service and audit schema ownership.
**Amends:** [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)'s local evidence
placement and [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)'s component
packaging. Shared Go mediation and asynchronous best-effort evidence remain.
**Tracking:** `zv0e`; remaining OpenShell audit release qualification is `hck.2`.

**Factual update — 2026-11-16:** CFN PR #78 published the additive OpenShell variants,
now consumed at `a4db709ea43d`. Named native campaigns verify local persistence;
[the audit specification](../specs/audit-persistence-settings.md#openshell-compatibility)
separates that evidence from production/release acceptance. This updates the
implementation status without changing the decision below.

## Context

Audit persistence belongs to CFN. The proxy's database, BFF, settings and private journal service
add another storage and API surface without being required for enforcement. Rafael requested their
removal from the OSS codebase and packaging, leaving CFN as the sole audit destination.

CF's pinned enforcement service already publishes `AppendAuditRecord`. Envoy and SHADi can enqueue
their evidence directly through the same CF client used for dispositions. Audit availability must
remain separate from enforcement and from protected installation ownership.

## Decision

Remove the proxy audit database and migrations, BFF/query/settings services, proxy-owned audit
protobufs and dedicated `ioc-mediation-core` executable/service. Remove their image selectors,
configuration, journal listener credentials and DB wiring from runtime packaging and demos.
Keep the Go mediation core as an in-process library shared by the adapters.

Each adapter uses one bounded volatile delivery queue and calls CF-owned
`ioc.cf.enforcement.v1.Enforcement/AppendAuditRecord` with generated CF types. Policy and audit
share the configured CF endpoint, authenticated transport and connection. Former journal
certificates are not CFN credentials. Adapter transport keys, peer mTLS and native workload identity
protections retain their separate trust boundaries.

`AUDIT_QUEUE_CAPACITY` defaults to 256; `AUDIT_RPC_TIMEOUT` defaults to 2 s per attempt. Enqueue
never blocks enforcement. Retry transient failures with the same audit ID and content. A matching
committed receipt is required for delivery; missing/mismatched IDs and unexpected duplicate-status
responses cannot be acknowledged as success. Invalid, unsupported or unauthorized records are
dropped permanently. Overflow, shutdown or crash may lose evidence; there is no local spool,
durable audit outbox or database fallback.

Audit failure cannot prevent startup, activation or a mediated request. Acknowledged CFN
reachability is observation only. Missing disposition responses still use the existing static
failure posture, with fail-closed as the default. Audit retries never retry upstream execution.

Retain durable controller installation state, signer keys, ownership receipts, retirement state,
physical qualification and activation leases. These establish authority to manage and admit
workloads; they do not persist audit evidence and must not be removed as database cleanup.

The pinned CFN schema does not support OpenShell middleware audit variants. Preserve an explicit
unsupported result and permanent delivery failure until `hck.2` supplies the additive upstream
contract and generated-client/readback qualification. No local storage or fabricated variant fills
that gap.

## Consequences

- CFN owns audit ingestion/storage, reads, retention, backup and access control. The proxy exports
  operational logs and delivery metrics, not historical audit/query/settings APIs.
- Existing local audit history is not migrated or exposed by the proxy. No CF/OXP database or
  policy service is removed by this decision.
- Demo and reusable deployment paths use direct CFN delivery. Fixture readback remains explicitly
  test-only; production persistence requires independent CFN readback evidence.
- CFN append and disposition are separate operations on the published CF-owned service. Final
  audit delivery remains distinct from pre-decision activity publication and the deferred tracing
  contract. [0033](0033-content-availability-and-item-identity-before-enforcement.md) remains a
  historical proposal already superseded by [0036](0036-cfn-enforcement-contract-v1.md); this decision
  adds no content-bearing policy request or new tracing service.
- Accepted design, source implementation and runtime qualification remain separate claims. Prior
  local-journal campaign evidence is historical and does not qualify the new direct delivery path.

[CFN audit persistence](../specs/audit-persistence-settings.md) defines the delivery obligations;
[request log](../specs/request-log.md) defines evidence semantics and loss boundaries.
