# SHADi Sender Authorization

## Scope

The trusted host installs `DispatchVerifier` through upstream SHADi's public
`LiveA2ATaskAdapter::with_verifier` / `AgentVerifier` extension point. The pinned,
unmodified revision is `9d7d3b166d5c88f033951ba0dca913c49422b75f`. It requires no
hook fork, private executor copy or instrumentation SDK in the agent's business
logic. The operator still supplies a trusted host and an adapter for its agent.

The verifier runs synchronously before outgoing A2A transport invocation. The
destination host uses public A2A executor APIs and verifies the destination DID,
sender signature and configured membership before application execution. Those
checks are **not an external receiver authorization gate**. A received reply is
an observation only. Native MCP relay enforcement is not provided by this adapter.

## Authorization API

The private Go adapter exposes HTTPS `POST /evaluate` with mandatory verified
client certificates. Operator JSON configuration maps one certificate URI SAN
to a MAS, agent ID, local host name, DID and SLIM name. Explicit source/destination
routes constrain same-MAS destinations. No identity in a sandboxed payload can
override this binding. Ambiguous certificates and unknown peers are rejected.

The JSON request is references only:

```json
{
  "evaluation_id": "local-shadi-evaluation-id",
  "message_id": "a2a-message-id",
  "local_agent": "loan-advisor",
  "destination_did": "did:key:registered-destination",
  "point": "sender",
  "trace_id": "0123456789abcdef0123456789abcdef",
  "span_id": "0123456789abcdef",
  "send_trace_id": "0123456789abcdef0123456789abcdef",
  "send_span_id": "fedcba9876543210"
}
```

The protected activity pair is sent to the existing CF client. The active SHADi
send span is retained separately and must share the trace, but not the activity
span. No plaintext is placed in CF metadata, and no synthetic session ID: the optional request
field `session_id` (the sender's Observe session, validated like any correlation ID) is forwarded as the
registered extra key `ioc.observe.session_id` (ADR 0042) and omitted when absent.
The registered profile is `ioc.transport=slim`, `ioc.adapter=shadi_verifier`;
SLIM source/destination names are required, session metadata is not. Legacy relay
metadata validation remains strict for compatibility; its runtime is retired.

Only HTTP 200 with the matching evaluation ID, a valid authorization-record UUID
and `decision: "allow"` permits sending. Explicit denial, unsupported CF actions,
invalid references, overload, deadline, TLS/HTTP failure and malformed replies all
fail closed. The host owns a bounded queue and one reusable mTLS HTTP client on a
dedicated worker. The total five-second deadline includes queue wait. A delayed
approval cannot resume a timed-out caller. The Go adapter bounds concurrent work
and uses its existing CF deadline inside a four-second request budget.

The reusable host neither publishes content nor reads OXP. Demo instrumentation
publishes the exact held message as a completed proposed-activity span, waits for
visibility, then supplies that activity pair. This preserves the published CF
protobuf without treating the unfinished send span as content already available.

The private API also accepts optional `decision_deadline_ms`, an integer Unix
timestamp in milliseconds. The NOA caller supplies the same field at the top
level of the private Unix-socket frame; `activity` remains the trace/span pair.
The host bounds queue/HTTP waiting and Go bounds CF evaluation by the earlier of
this deadline and their configured budgets. Missing fields preserve existing
callers; malformed or expired fields fail closed and cannot extend a budget.
This is not a deadline for later LLM execution or reply observation and adds no
field to the CF protobuf.

## Observation API

HTTPS `POST /observations` uses the same certificate/route binding. It accepts
the authorization metadata plus `record_id`, `authorization_record_id`,
`started_at`, `completed_at`, `latency_ms`, optional `response`,
`response_truncated`, `original_response_bytes`, and an `error_code` from
`transport_error`, `remote_error`, `timeout`, `canceled`, or empty on success.

Only the trusted host reports replies. The endpoint applies the existing capture
policy and appends a typed record to the existing asynchronous journal. HTTP 202
does not acknowledge durable persistence. The host reporter also uses a bounded
best-effort queue; observation failure does not retroactively change a send.
The authorization link is asserted by the authenticated host, not checked through
a synchronous mediation-core lookup. A reply may arrive before its authorization is
persisted, or remain unpaired if best-effort delivery drops the authorization.
The mediation-core's HTTP audit endpoints remain read-only. Its separate
[settings API](audit-persistence-settings.md) selects persistence destinations for all adapters.
See [Request Log](request-log.md) for
storage, filtering, counts and historical-record semantics.

## Runtime Configuration

`ioc-shadi-verifier` consumes the existing CF, failure-posture, capture and audit
journal settings. It requires `fail_closed`, `SHADI_VERIFIER_CONFIG`, and
`SHADI_VERIFIER_TLS_CA_FILE`, `SHADI_VERIFIER_TLS_CERT_FILE`,
`SHADI_VERIFIER_TLS_KEY_FILE`. `SHADI_VERIFIER_ADDRESS` defaults to `:8443`.
Its `/metrics` endpoint shares the private mTLS listener.

Reusable Rust code is in `crates/ioc-shadi-verifier` and `crates/ioc-shadi-host`. The latter also builds the
`ioc-shadi-host` binary (`deployments/docker/Dockerfile.ioc-shadi-host`), a host that serves the private send socket
(`HOST_ROLE=ingress`) or hands authorized messages to an HTTP application (`HOST_ROLE=http-executor`,
`HOST_EXECUTOR_URL`).
Demo orchestration and OXP instrumentation stay in `demos/docker-compose/noa`. The optional
private Unix-socket frontend accepts only held body, registered destination and
published activity; it is not mounted into sandboxed workers. It is operator-owned
IPC, not an untrusted public API.

## Limits and Verification

Sender authorization does not prove delivery, execution, receiver enforcement,
or universal non-bypassability. Hosts, credentials and operator configuration are
trusted. NOA retains its narrower demo-specific boundary. LLM/MCP operations
remain outside A2A enforcement. A compromised trusted host is outside this model.

Unit, mTLS, PostgreSQL, Explorer and actual Envoy filter/journal checks cover the
additive contract. The isolated SHADi integration also tests Linux cleanup across
root setup and nonroot runner ownership, including setup failure, without changing
runtime key ownership or `0600` permissions.
Container CI runs normal Go adapter/core tests on native AMD64 and ARM64 runners,
and the race detector separately on native AMD64. Runtime binaries cross-compile
with CGO disabled; test stages execute on the target architecture and do not inherit
the runtime compilation stage. Runtime images remain dual-architecture.
The [2026-10-08 demo qualification](../../demos/docker-compose/noa/README.md)
separately exercised real CF/OXP, exact activity references, independent execution
counts and allow/block/outage behavior. Do not infer production security or
Kubernetes qualification from those bounded demo runs.
