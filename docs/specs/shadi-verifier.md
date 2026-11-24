# SHADi Sender Authorization

**Release status — 2026-11-03:** SHADi is postponed from the December release by
[ADR 0045](../decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md);
AgentBridge's December enforcement point is the OpenShell middleware adapter.
The contract below still governs SHADi.

The [automatic setup specification](adapter-setup.md) defines the canonical deployment input
and lifecycle implemented by the shared Docker/Kubernetes controller. It generates the trusted
host registry, peer/route configuration and cryptographic credentials from supplied MAS, agent
and MCP IDs plus supported deployment facts. Both the verifier and trusted hosts enforce a
matching generation lease. Application assertions cannot override the authenticated registry.
Offline tests establish implementation checks; live deployment acceptance remains a separate
qualification. See the [specification index](README.md) for adapter coverage.

## Scope

The trusted host installs `DispatchVerifier` through upstream SHADi's public
`A2AChannelBuilder` / `AgentVerifier` extension point. The pinned,
unmodified revision is `9d7d3b166d5c88f033951ba0dca913c49422b75f`. It requires no
hook fork, private executor copy or instrumentation SDK in the agent's business
logic. The operator still supplies a trusted host and an adapter for its agent.

The host retains a SLIM connection, authenticated application and runtime per peer.
Each message gets a fresh signed envelope, channel, session and `DispatchVerifier`;
connection reuse never caches an allow verdict. Optional `preconnect` entries in
`host.json` name configured peers to connect before the private send socket becomes
ready. Existing configurations default to lazy connection. NOA derives these entries
from its allowed outgoing routes and starts receiver hosts first. Cold TLS and
subscription setup therefore occur before the application's unchanged 2s decision
budget. Startup connection failure prevents readiness; no business message is retried.

The verifier runs synchronously before outgoing A2A transport invocation. The
destination host uses public A2A executor APIs and verifies the destination DID,
sender signature and configured membership before application execution. Those
checks are **not an external receiver authorization gate**. A received reply is
an observation only. Native MCP relay enforcement remains retired; the experimental
sender transport described below is separate from SHADi's A2A extension point.

### Experimental native MCP sender

`crates/ioc-slim-mcp-host` pins the public, unmerged MCP verifier branch at
`39f0b849fa71b7beb124f762a75414010f180087`. It calls the same Go `/evaluate`
and `/observations` endpoints and shares the existing CF client, volatile audit delivery and
capture policy. No SHADi upstream changes are needed.
The upstream proposal is closed without merge; the current pin remains an
experimental fork dependency. The [dependency and release path](../../crates/ioc-slim-mcp-host/README.md)
defines the acceptance, release and requalification prerequisites for replacing it.

MCP requests set `protocol=mcp`, `destination=org/namespace/server`, and
`tool_name`, omitting `destination_did`. The authenticated certificate still
binds the source. Operator routes must explicitly set `protocol=mcp` and a
nonempty `tools` allow-list; an A2A route never grants MCP access. CF sees
the original activity pair, `ioc.item.kind=tool_call` and configured SLIM names;
the audit uses `protocol=mcp`, `item_kind=mcp.tool_call` and the tool name in
its route. Tool arguments never enter CF's metadata envelope.

SDK `_meta.traceparent`, optional `session.id` and `event.id`
are retained as references; the host generates a distinct child send span.
Only `tools/call` is gated. Discovery, direct unconfigured paths, LLM calls,
receiver authorization and production isolation are outside this experiment.
See the [host contract](../../crates/ioc-slim-mcp-host/README.md).

## Authorization API

The private Go adapter exposes HTTPS `POST /evaluate` with mandatory verified
client certificates. Operator JSON configuration maps one certificate URI SAN
to a MAS, agent ID, local host name, DID and SLIM name. Explicit source/destination
routes constrain same-MAS destinations. No identity in a sandboxed payload can
override this binding. Ambiguous certificates and unknown peers are rejected.

The JSON request is references only. An optional `event_id` carries the SDK's
`a2a.message.sent` event ID (the `event.id` the SDK puts in the carrier Envoy reads) as the
registered CF extra `ioc.observe.event_id`, like `session_id` for `ioc.observe.session_id`
(ADR 0042). The demo instruments its custom transport through the SDK runtime event API before
starting the decision budget: it emits `a2a.message.sent` and, as its child, the pre-call
`tool.started`, and references that event's current task span. Reusable enforcement
forwards the bounded ID; it does not publish content. Missing fields retain the legacy behavior.

New hosts set `application_evidence=true`
to receive `returned_disposition` and `degradation_reason` in the verdict, retaining
receipts for classified denials/failures. Requests without that flag retain the
legacy response shape, including its strict Rust decoder compatibility.

The request shape is:

```json
{
  "evaluation_id": "local-shadi-evaluation-id",
  "message_id": "a2a-message-id",
  "local_agent": "loan-advisor",
  "destination_did": "did:key:registered-destination",
  "point": "sender",
  "application_evidence": true,
  "event_id": "native-sdk-message-sent-event-id",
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
dedicated worker. Its default five-second total deadline includes queue wait; the reusable
Rust configuration accepts a positive budget up to 30 seconds. A delayed
approval cannot resume a timed-out caller. The Go adapter bounds concurrent work
and uses its existing CF deadline inside a four-second request budget.

The reusable host neither publishes content nor reads OXP. Current NOA instrumentation publishes
Observe events before the decision budget and supplies the active activity pair and optional event
reference. The historical custom completed proposed-span publisher and OXP visibility polling were
removed on 2026-10-14. The CE owns evidence retrieval; forwarding an activity reference alone does
not establish pre-decision visibility or completeness. See the
[activity evidence contract](enforcement-contract.md#activity-identity-and-evidence).

The private API also accepts optional `decision_deadline_ms`, an integer Unix
timestamp in milliseconds. The NOA caller supplies the same field at the top
level of the private Unix-socket frame; `activity` remains the trace/span pair.
The host bounds queue/HTTP waiting and Go bounds CF evaluation by the earlier of
this deadline and their configured budgets. Missing fields preserve existing
callers; malformed or expired fields fail closed and cannot extend a budget.
Within that bound, Go reserves 10% of the remaining time, capped at 100ms, for
returning the classified verdict and authorization link. CF evaluation ends
earlier so a CF timeout can still produce a host `degraded`/`not_called`
observation before the sender stops reading. This reserve does not extend the
decision deadline or guarantee observation delivery if the HTTP connection fails.
This is not a deadline for later LLM execution or reply observation and adds no
field to the CF protobuf.

When the post-CF activation check rejects a held ALLOW because the grant expired or
changed, the verifier denies the send and records the returned ALLOW with
`activation_expired_or_replaced`. The authorization record leaves applied outcome and
upstream invocation unspecified: authorization alone does not establish application.
A unit regression exercises the CFN append client's validation and receipt path.
The opt-in `TestLiveActivationRetirementAfterCFAllow` also exercises the handler,
file lease and delivery worker against real CF/CFN services in
[Docker](../../demos/docker-compose/example-mas/validation.md)
and [Minikube](../../demos/mini-kube/example-mas/validation.md).
It controls revocation immediately after a real ALLOW and independently verifies the
committed record. This is a handler fault-injection qualification, not a native sender
retirement-race or production occurrence claim.

## Observation API

HTTPS `POST /observations` uses the same certificate/route binding. It accepts
the authorization metadata plus `record_id`, `authorization_record_id`,
`started_at`, `completed_at`, `latency_ms`, optional `response`,
`response_truncated`, `original_response_bytes`, and an `error_code` from
`transport_error`, `remote_error`, `timeout`, `canceled`, `blocked`,
`authorization_unavailable`, or empty on success. New hosts additionally report
`returned_disposition`, `applied_outcome`, `upstream_invocation` and
`degradation_reason` from the received verdict and local application. These fields
are validated together: allowed means transport attempted (or completed on a reply),
blocked means no transport invocation, and failed/unsupported authorization means
no invocation with an explicit failure classification. A transport error after an
allow stays allowed/attempted, as in Envoy. These are host assertions, not proof of
successful remote business execution. Older reply-only payloads remain unspecified.

Only the trusted host reports application/reply evidence. The endpoint applies the existing capture
policy and enqueues a typed record for direct asynchronous CFN delivery. HTTP 202
does not acknowledge durable persistence. The host reporter also uses a bounded
best-effort queue; observation failure does not retroactively change a send.
The authorization link is asserted by the authenticated host, not checked through
a synchronous persistence lookup. A reply may arrive before its authorization is
persisted, or remain unpaired if best-effort delivery drops the authorization.
CFN is the sole persistence destination. The proxy exposes no audit/settings API.
See [CFN delivery](audit-persistence-settings.md) for receipts, retries and loss semantics, and
[Request Log](request-log.md) for evidence correlation.

## Runtime Configuration

### Deployment identities and generated setup

The deployment owner supplies existing canonical IDs in one versioned identity configuration
and selects exact local workloads. Workspace remains `default`. `ioc-operator` joins those
references with scoped Docker/Compose or Kubernetes deployment facts and propagates `MAS_ID`,
`AGENT_ID` or `MCP_SERVER_ID`. It generates the certificate-to-identity registry, trusted host
roles, private IPC/executor settings, peer connections, supported routes/tool constraints and
preconnect entries from one immutable generation. Local aliases, DIDs and SLIM addresses remain
transport identifiers; none establishes a CFN ID. MCP destinations retain resource kind and the
supplied server ID in the existing destination string field.

The controller does not query CFN, resolve identities by name/URL, inspect SDK/OXP data for setup,
or validate registry membership. Owners reflect CFN-only changes in the deployment input.
`GetDisposition` remains the per-message enforcement exchange. Unsupported integration stays
inactive; configuration generation does not expand the A2A or native MCP coverage above.

Owned credentials use the installation signer and the actual SHADi identity implementation.
Physical hosts receive distinct mTLS keys/certificate URI bindings. Explicitly grouped replicas
can retain their shared logical transport identity without independently claiming another CFN ID.
The controller stages immutable artifacts, qualifies physical bindings and steering, then renews
bounded activation. Changes and credential rotation follow the same fenced replacement path.

A runnable verifier requires a controller activation reference. It checks that grant before CF
and before releasing an allow, and includes its epoch/generation/revision/absolute validity in
the private response. Trusted sender hosts require their own generated activation reference;
they independently read the protected Docker control file or watch the exact Kubernetes binding
using a host-only projected token, CA and Pod UID. Receipt checks before transport reject a
mismatched generation, revoked/expired grant or expired held allow. Monotonic deadlines prevent
wall-clock rollback or renewal from extending an already issued receipt. This is independent of
CF failure posture and introduces no CFN discovery API or additional controller service.

After a send finishes, channel cleanup enters a terminal phase. It still requires DID proof,
but does not re-evaluate the original admission receipt or change the recorded execution outcome.
The channel rejects any further business request. A response that arrives after admission expiry
therefore remains evidence of work already forwarded; expiry before forwarding still prevents execution.

The [Docker guide](../../deployments/compose/enforcement-proxy-runtime/README.md) describes the
canonical deployment workflow. The old standalone alias registry/credential generator is removed.
NOA Docker and Minikube now consume generated setup and canonical identity artifacts;
the manual demo credential and registry generators are removed. Offline renderer, real-identity
issuance, gate and cancellation tests do not establish the full live Docker/Minikube acceptance
matrix; runtime qualification must use actual deployment identities and real CF/CE behavior.

### Current verifier settings

`ioc-shadi-verifier` consumes the existing CF, failure-posture, capture and audit
queue settings. It requires `fail_closed`, `SHADI_VERIFIER_CONFIG`, and
`SHADI_VERIFIER_TLS_CA_FILE`, `SHADI_VERIFIER_TLS_CERT_FILE`,
`SHADI_VERIFIER_TLS_KEY_FILE`. `SHADI_VERIFIER_ADDRESS` defaults to `:8443`.
Its `/metrics` endpoint shares the private mTLS listener.

CF disposition and audit delivery share CF transport settings. The client can load owner-supplied
CA/client TLS files, but generated Kubernetes SHADi and reusable Docker recipes have no dedicated
CF credential projection input. Owner integration must make the referenced files available and
qualify that path; private host/verifier credentials are not reused as CFN identity. Default TLS
with system trust is supported without claiming packaged custom client-mTLS qualification.

Reusable Rust code is in `crates/ioc-shadi-verifier` and `crates/ioc-shadi-host`. The latter also builds the
`ioc-shadi-host` binary (`deployments/docker/Dockerfile.ioc-shadi-host`), a host that serves the private send socket
(`HOST_ROLE=ingress`) or hands authorized messages to an HTTP application (`HOST_ROLE=http-executor`,
`HOST_EXECUTOR_URL`).
Demo orchestration and OXP instrumentation stay in `demos/docker-compose/noa`. The optional
private Unix-socket frontend accepts only held body, registered destination and
published activity; it is not mounted into sandboxed workers. It is operator-owned
IPC, not an untrusted public API.

## Native contained application profile

The generated native profile now requires the [node guard](../../deployments/node-guard/README.md)
and signed Pod/generation/netns/artifact proof before credential installation or activation.
Applications use an explicit nonroot UID distinct from trusted host UID 65532, cannot mount
transport/control credentials, and have no initiated network exit. Private trusted-host IPC is
the business path. Kernel ingress denies direct external backend sockets; qualified HTTP
executors use loopback. A declared public sender can use a trusted listener that forwards only
`POST /ask` and `GET /ready` to its own application. The application uses local listener probes
that require no network connection.

Native NOA LLM clients use the generated provider socket to reach the exact configured
model destination through CF authorization. The Example MAS and NOA send Observe SDK
telemetry through a separate socket that accepts only OTLP writes to the designated collector.
The operator reuses the verifier image for these listeners. Existing Docker sender-host recipes
remain cooperative. OpenShell retains its own sandbox.

## Limits and Verification

Sender authorization does not prove delivery, execution, receiver enforcement,
or universal non-bypassability. Hosts, credentials and operator configuration are
trusted. Native NOA provider and MCP operations use their own authorization paths.
The experimental native MCP sender has the explicit tools-only boundary above. A compromised trusted host is outside this model.

Unit, mTLS, CF-owned codec/client and direct-delivery fixture checks cover the additive contract;
live production CFN persistence and transport qualification remain separate. The isolated SHADi integration also tests Linux cleanup across
root setup and nonroot runner ownership, including setup failure, without changing
runtime key ownership or `0600` permissions.
When private CI is enabled, container CI runs normal Go adapter/core tests on native AMD64 and ARM64 runners,
and the race detector separately on native AMD64. Runtime binaries cross-compile
with CGO disabled; test stages execute on the target architecture and do not inherit
the runtime compilation stage. Runtime image packaging targets both architectures. These private
jobs and publication are currently paused unless `PRIVATE_CFN_CI_ENABLED=true`; see
[CI availability](../../scripts/README.md#ci-availability). Public CI success alone does not
establish that these tests ran or that current-main images were published.
The [2026-10-08 demo qualification](../../demos/docker-compose/noa/README.md)
separately exercised real CF/OXP, exact activity references, independent execution
counts and allow/block/outage behavior. Do not infer production security or
Kubernetes qualification from those bounded demo runs.

### Native provider mediator implementation (2026-11-18, draft)

The verifier image includes `--provider`, a private Unix HTTP listener at
`/run/provider/http.sock`. Native planning derives exact provider routes from canonical
external destinations and the declared `OPENAI_BASE_URL` / `AI_GATEWAY_BASE_URL`.
The operator installs a separate trusted sidecar with read-only application access to
that socket, bounded requests and the same activation authority. Every accepted
request passes CF authorization before the configured upstream call; redirects,
arbitrary proxy destinations and unsupported framing are rejected.

Application clients explicitly use the generated `IOC_SHADI_PROVIDER_*` URL and
Unix socket contract. The native NOA demo adapts its ChatOpenAI clients to this
contract and correlates model calls with Observe activities. Direct application
sockets remain denied.

The isolated 2026-11-24 NOA qualification exercised the provider with a local
HTTP model fixture and Observe SDK 1.1.2. It established functional ALLOW/BLOCK,
audit and event correlation for those inputs. A trusted-TLS regression separately
covers an upstream advertising HTTP/2. Production qualification remains pending.

The trusted provider publishes a bounded `llm.started` event from the exact retained
OpenAI request body to the cluster-local collector before CF authorization. Its
MAS, source and destination come from operator-owned configuration. The event
carries a SHA-256 body digest and a fresh randomly generated authorization span.
The application's carrier supplies trace correlation; its span cannot select the
activity submitted to CF. The upstream receives the same retained bytes and the
new activity reference. Collector rejection and unavailable evidence fail closed.

Each request, including a repeated carrier, creates a new event and requires a
fresh CF decision. This provides replay-safe authorization of the held content;
duplicate execution prevention is a separate requirement. The live qualification
offers opt-in sensitive-content substitution through an explicitly configured
`NOA_SHADI_PROVIDER_RECEIPT_URL`. It uses the deployed application's model,
an earlier permitted application carrier and an earlier provider-owned ALLOW reference, from application UID 10001.
It checks model effects, persisted CFN records and the exact CE/OXP event body and
identity. Qualification assumes trusted provider code, operator configuration and
the existing local collector/OXP boundary.
