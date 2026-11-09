# OpenShell Middleware Integration

<!-- kind: source -->

Updated 2026-11-09. The middleware and Docker integration are on main through PR #371,
with canonical external-identity integration through PR #373. Named local qualification is scoped
below; merging or publishing images does not establish production or December release acceptance.
[ADR 0045](../decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) owns accepted
scope; the [LLM amendment](../decisions/0046-proposed-december-llm-http-coverage.md) remains Proposed.

## Pinned upstream

Official NVIDIA OpenShell v0.1.6, revision `ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47`.
No upstream code patches. The reference checkout is read-only input, not a build dependency.
Use released CLI artifacts with checksum verification and official gateway/supervisor/sandbox
images; record all resolved image digests in runtime evidence. The reference pins gateway
`ghcr.io/nvidia/openshell/gateway:0.1.6@sha256:f0b36dba21d282c52e498c25289658cfd6cd4f343b0069fde5609e25b002cdea`.
The locally acquired official sandbox reports
`ghcr.io/nvidia/openshell/sandbox@sha256:1038eb5c1f191fa3c34684fd7041b891c78ec570979d487f36e06e08f91bfb63`.
The official supervisor index is pinned at
`sha256:ce859a7d77ee515d3fe0b3c7dc61286516f402eb1d25c761d806d9ae5ed96c0b`;
the complete references are in the demo's [pin file](../../demos/docker-compose/noa/openshell/upstream.json).
Acquisition pins artifacts; it does not qualify their live isolation or middleware behavior.

The current [v0.1.6 extension contract](https://docs.nvidia.com/openshell/v0.1.6/extensibility/overview)
differs from the older RFC description in ADR 0045. Validate against the
[pinned protobuf](https://github.com/NVIDIA/OpenShell/blob/ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47/proto/supervisor_middleware.proto),
not a moving development branch.

## Authentication and identity

The gateway discovers middleware through authenticated `Describe`/`ValidateConfig`. TLS verifies
the middleware server using normal hostname checks; `tls_ca_cert_path` supports a public CA-only
bundle. Gateway-signed EdDSA extension JWTs authenticate gateway and supervisor calls. Validate
`typ=openshell-ext+jwt`, EdDSA signature, issuer `openshell-gateway:<gateway_id>`, exact audience,
expiry/not-before claims and caller kind. Unsupported critical JWS headers and `b64` are rejected.
The adapter pins one operator-provided Ed25519 public key; `kid` is not a trust selector and no
JWKS lookup or overlapping signing-key rotation is implemented. Supervisor calls bind sandbox ID to request context and to
the controller's canonical MAS/member mapping. Application headers cannot select a caller.
Repeated valid tokens are allowed by the upstream contract, not single-use challenges.

There is no upstream middleware mTLS-client support or overlapping signing-key rotation.
Plaintext `allow_insecure_transport` sends no credentials and is excluded from packaged setup.
Service trust, gateway signing trust, supervised upstream TLS trust and native client trust are
different inputs. No client may disable certificate verification to make the demo work.
See [v0.1.6 configuration](https://docs.nvidia.com/openshell/v0.1.6/how-it-works/gateways/configuration).

## Authorization and evidence

`HTTP_REQUEST/PRE_CREDENTIALS` runs after OpenShell network/L7 admission and before credentials or
upstream transmission. The Go middleware calls the same CF client/core/journal as Envoy and SHADi.
Only explicit CF ALLOW permits forwarding. Denial, unsupported actions, invalid references,
timeouts and errors deny. Generated registrations select `on_error: fail_closed`; the middleware
does not implement a second decision engine or forward requests itself.

After authentication binds a known workload, local admission failures (body limits, saturation,
inactive bindings and invalid deadlines) enqueue authorization-rejection evidence without a CF
call or body capture. Unauthenticated or unregistered callers cannot create trusted workload
records. This uses the same best-effort journal, not a separate failure store.

`HTTP_RESPONSE/PRE_RETURN` is a separate event stream correlated by gateway, sandbox and request
IDs. Its bounded, expiring observations are not a receiver execution receipt. No response callback
is another authorization. Missing callbacks, compressed/partial/no-transform bodies and lost
terminal events must not become fabricated response content or a client-delivery guarantee.
The shared journal remains asynchronous and best effort; its outage does not gate enforcement.
Response diagnostics log fixed reasons for missing/expired/ambiguous correlation, correlation or
capture capacity, and target mismatches. Each reason logs at most once per 30 seconds with its
cumulative event count; counts are not distinct lost-record totals. Known MCP control responses
are skipped separately at debug level. Control tracking saturation has a separate warning;
an untracked callback is reported as missing correlation, not inferred to be a business call.
Counters and correlation state are process-local and reset on restart. Expiry is checked lazily
on the next request or callback, not by a background collector.

Native activity trace/span IDs remain distinct from OpenShell request, sandbox and evaluation IDs.
Resolve real activity records in OXP; matching a trace ID alone, a generated UUID or an HTTP error
does not prove reference availability, CF evaluation or destination non-execution.

### CFN audit compatibility

Do not qualify OpenShell with the CFN destination introduced by
[PR #372](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/pull/372) until its pinned
[CFN schema](https://github.com/cisco-eti/ioc-scale-cfn-svc/blob/2fbeba462aac/api/proto/enforcement/v1/enforcement.proto)
supports the middleware variants. At that revision, strict conversion rejects
`middleware_authorization` (field 27) and `middleware_response_observation` (field 28); the journal
treats this as a permanent failure. Internal PostgreSQL storage is unaffected. Dual mode may
retain an internal copy, but does not deliver these records to CFN.

The additive CFN update must preserve `MiddlewareContext`, `MiddlewareAuthorization` and
`MiddlewareResponseObservation` from the [proxy schema](../../backend/api/spec/proto/ioc/proxy/v1/audit_service.proto),
including response linking and bounded capture. Variant validation must retain unknown
execution/upstream states, permit local admission rejection without fabricated activity IDs,
and keep responses separate from decisions. Strict decoding must remain enabled; neither
discard unknown fields nor encode these observations as SHADi or completed-execution records.
Both integrations are now on main with this limitation retained explicitly as `hck.2`.
Use `AUDIT_PERSISTENCE_MODE_INTERNAL` for OpenShell debug runs. Once CFN publishes the additive
schema, pin its generated client and extend the existing conversion tests with authorization,
local rejection and linked response fixtures, then verify CFN persistence/readback and unchanged
decision counts. The current Envoy/SHADi CFN qualification does not cover middleware variants.

## Installed boundary

The initial NOA profile selects exact method/scheme/host/port/path HTTP/1.x targets with no query:
configured A2A sends, MCP `tools/call` and configured LLM HTTP requests. MCP discovery (including
`server/discover`), bodyless GET event streams and DELETE session termination are explicit
protocol-only routes; none permits a message-bearing request to bypass CF. Telemetry has a distinct endpoint and is not presented as governed
business traffic. Authenticated, registered sandboxes may use only their exact allowlisted MCP
control methods before business activation, so native discovery can complete during startup.
These control calls do not consult CF or represent a business authorization; A2A, `tools/call`
and LLM requests still require the active runtime grant. Browser ingress reaches the moderator via upstream OpenShell forwards and is
ungated. Routing-only ingress may terminate TLS, but makes no CF or policy decision.

MCP services require exactly one replica, including when replicas are set through Compose
`scale` or `deploy.replicas`. The ingress tunnel selects a backend per TCP connection, not by
MCP session; replicating a stateful server could send an initialized session to another server.
The planner rejects this configuration before provisioning instead of implementing session-aware
routing. TCP half-close is directional: the tunnel forwards EOF while draining the other
direction under its existing connection and timeout limits.

Compose dollar escapes are decoded once at the OpenShell model boundary, before image defaults
are merged. Image-provided commands and probes keep their literal dollars. Multiple A2A aliases
may reference the same endpoint: application aliases are retained, with one authorization route
per distinct target and operation.
Image environment defaults are passed as explicit sandbox environment, with Compose and generated
route values taking precedence; OpenShell-owned session/control defaults retain their upstream
behavior. This keeps readiness probes consistent with application startup:
v0.1.6 `sandbox exec` otherwise clears image environment. Image values remain literal and are not
stored in controller plans or receipts; the existing private temporary environment file is removed
after sandbox creation.
Shell-form healthchecks resolve the pinned image's `Config.Shell` (or Linux's `/bin/sh -c`
default) into exact exec arguments before planning. Shell options and probe argument boundaries
are preserved; exec-form healthchecks bypass the shell. Qualification does not substitute another
shell, so options such as Bash `pipefail` retain their readiness semantics.

HTTP/2/3, gRPC and SLIM, opaque TLS, `tls: skip`, unselected hosts, WebSocket frames and arbitrary
application egress are not covered by this profile. Sandbox containment and middleware selection
are separate properties; neither establishes universal non-bypassability. Privileged Docker/host
operators remain outside the boundary. The gateway needs trusted Docker access; workloads must
not receive the Docker socket, signer, middleware keys or installation state.

## Setup and qualification

Keep the flavor boundary narrow: OpenShell owns transport authentication, sandbox/policy
translation and middleware mapping. Authorization, CF configuration/client, capture, journal,
controller reconciliation, persistence and read/UI surfaces remain common. The NOA Docker profile uses
the same running CF/OXP, mediation core, PostgreSQL and Explorer as the Envoy and SHADi Docker
demos. One protected owner file, canonical identity input and controller installation survive
adapter switches; only adapter/workload resources are retired. There is no parallel backend
or per-flavor database. Native OpenShell generation files are separate from application PKI
artifacts so switching to Envoy/SHADi does not create unused credentials or relax key-loss checks.

The Docker demo supports both owned bootstrap and external canonical YAML attachment through
the [automatic setup contract](adapter-setup.md#canonical-input-and-native-projections). External attachment has
no provisioning receipt. The controller watches the canonical source, explicitly projects its
workload references and records each actual sandbox UUID without changing canonical IDs. Owned
bootstrap receipt validation remains mandatory. YAML changes and unexpected physical instances
revoke old generations before fresh activation; browser ingress gets no fabricated sandbox.
Generated mappings include the canonical `workload_ref` as provenance, independent of JWT caller
selection. The verifier uses that reference and expected ID, so equal strings across agent/MCP
kinds do not collide in a raw-ID role dictionary.
The [migration contract](adapter-setup.md#contract-for-the-demos-reorganization-migration) lists
the required changes for the separate demos repository. External-identity adoption has offline
regression coverage; the complete live onboarding/switching matrix remains pending.

The [automatic setup contract](adapter-setup.md) remains canonical: supplied existing MAS/member
IDs, native deployment context and protected installation policy, never CFN name/URL lookup or an
owner-maintained adapter route table. The controller owns native CLI provisioning, middleware
configuration, credentials, forwards, physical bindings and scoped retirement. The
[NOA guide](../../demos/docker-compose/noa/openshell/README.md) describes its development input.
Before retirement, a stopped recorded administrative client is restarted only after ownership
and recorded trust checks. A deleted client is recreated from the saved generation's pinned image
and verified trust, without application services or ingress ports. A matching recovery client can
be adopted after a lost creation acknowledgement. The receipt is updated before native deletion;
all sandbox inventory, label and UUID checks still apply. Missing/corrupt generation state,
changed trust, ambiguous or foreign clients leave retirement pending, never discard its receipt.
Saved `plan.json` has a dedicated 16 MiB limit, shared by materialization and recovery. Oversized
plans are rejected before publication/provisioning; recovery bounds its file read and still
rejects duplicate keys, unknown fields and trailing JSON. Other configuration files retain
their existing 1 MiB limit.

`OPENSHELL_MIDDLEWARE_IMAGE` selects the shared image (`ENFORCEMENT_OPENSHELL_TAG` in registry/tag
mode). The command consumes `OPENSHELL_MIDDLEWARE_CONFIG`,
`OPENSHELL_MIDDLEWARE_TLS_CERT_FILE`, `OPENSHELL_MIDDLEWARE_TLS_KEY_FILE`,
`OPENSHELL_MIDDLEWARE_ADDRESS` (default `:15090`) and `OPENSHELL_MIDDLEWARE_TIMEOUT` (default `3s`).
Health-check trust uses `OPENSHELL_MIDDLEWARE_TLS_CA_FILE` and
`OPENSHELL_MIDDLEWARE_TLS_SERVER_NAME`. Existing CF and journal settings are unchanged.
Setup rejects a journal writer SAN/allowlist mismatch before modifying credentials. Generated
credentials require `spiffe://ioc-noa-openshell/journal/openshell-middleware` in
`AUDIT_JOURNAL_WRITER_IDENTITIES`; pre-provisioned shared trust may use another allowed URI.
Its writer SAN is checked without reissuing its credentials. External journal validation mounts
only the existing journal directory, read-only, so Docker cannot create missing native state as root.
Generated binding deadlines must leave time for the configured CF deadline and denial handling.

Offline tests establish syntax and local contracts only. Require named real CF/CE/OXP runs for
allow/block, independent agent/tool effects, CF and middleware outages, concurrent correlation,
exact native activity references and actual image/isolation evidence. Outage tests need explicit
coordination because CF/OXP services can be shared. Absence of a required observation is an
incomplete qualification, not success.
Healthy controlled calls require a response linked to every authorization, with matching
native context and identities, HTTP 2xx, and a normal terminal event; zero or partial response
coverage cannot pass. Observed bodies must be stream-complete. Normal headers-only observations
may omit body completion, but must not claim body capture. These checks do not establish client
delivery or semantic application success. The verifier waits
within its existing bounded evidence window for asynchronous journal delivery. Denial and outage
checks do not require an upstream response.
The verifier resolves the UI port from the protected owner file (`NOA_UI_PORT`, default `18090`),
not inherited shell exports.

Before shared-stack consolidation, the 2026-11-05 local NOA qualification passed the complete controlled suite against real CF/OXP,
including independent effects, exact references, focused concurrent A2A, selected bypass probes
and both outage/recovery cases. The [development guide](../../demos/docker-compose/noa/openshell/README.md)
records the evidence and separate direct-provider HTTPS positive flow. This is not production,
performance/SLO or release acceptance. An earlier two-full-fan-out burst hit the unchanged CF
deadline and failed closed; that stress profile is not qualified. The research-preview dependency,
best-effort audit and Proposed LLM scope amendment remain unchanged.
