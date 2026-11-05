# NOA on OpenShell

Development integration, updated 2026-11-05. The existing NOA moderator, three specialists and native MCP
server run in actual NVIDIA OpenShell sandboxes. The application keeps its native HTTP A2A,
MCP and model clients. The existing demo UI reaches the moderator through an upstream
OpenShell forward; browser ingress is deliberately ungated.

## Run

Use the same CF and NOA `.env` inputs as the other NOA adapters. Configure the real model gateway,
key/model and local `DB_PASSWORD` (legacy `DEMO_AUDIT_DB_PASSWORD` is also accepted).
The audit password comes from the NOA owner env, not the CF env. No handwritten gateway TOML, adapter routes, identity
aliases or extra mandatory installation environment is needed.

```sh
make demo name=noa adapter=openshell infra=docker action=doctor
make demo name=noa adapter=openshell infra=docker action=up
make demo name=noa adapter=openshell infra=docker action=status
NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true make demo name=noa adapter=openshell infra=docker action=verify
make demo name=noa adapter=openshell infra=docker action=down
```

Coordinate `up`, switching and `verify` before using a shared Docker engine. Verification pauses
only the recorded NOA middleware (to hold its identity stable), stops the isolated NOA CF service,
then restores each dependency and starts fresh recovery calls.
For the middleware fault, a native probe is prepared before a brief maintenance hold of this
installation's dedicated controller. The real existing lease must remain valid before and after
the attempted call; no lease is written or extended. This distinguishes an unavailable authorization
endpoint from the controller retiring the sender first. Shared controllers are refused by this test.
It refuses unrelated CF project labels. It never targets the reference Financial demo or its
ports. `doctor`/`config` render inputs only; no runtime success is implied. OpenShell supports
Docker and `bootstrap=yes` here; existing Envoy/SHADi and Minikube actions are unchanged.

`build=true` builds the native NOA wrapper/UI and the shared middleware, mediation-core and
operator images. Private Go dependencies require `GITHUB_TOKEN` as a BuildKit secret.
`images=pull` uses the shared resolver, including `OPENSHELL_MIDDLEWARE_IMAGE` and
`ENFORCEMENT_OPENSHELL_TAG`; `build=false` reuses prepared local helpers. Official NVIDIA
[v0.1.6 images](upstream.json) are digest-pinned; the packaged CLI verifies release checksums.

Select native ARM64 application images on ARM64 Linux/Docker hosts, including Apple Silicon:

```sh
DEMO_PLATFORM=linux/arm64 make demo name=noa adapter=openshell infra=docker action=up
```

The published NOA application image supports both architectures. This selects the application
build and Compose platform explicitly; it does not force the shared Go tools to run under
emulation. Avoid AMD64/Rosetta application execution inside the sandbox on ARM64 hosts.

## Isolation and lifecycle

The launcher renders the existing CF deployment with the NOA CE/events overlay, removes fixed
container names, scopes volume/network names and publishes separate management/OXP ports.
`DEMO_COMPOSE_OVERRIDE` participates in that render. No unrelated CF containers are stopped or
recreated. The CF services retain their original internal DNS and the real Demo CE/OXP contracts.

| Surface | Default |
|---|---|
| Existing NOA UI | `127.0.0.1:18190` (`NOA_UI_PORT` override) |
| Isolated CF management / UI | `127.0.0.1:19000` / `127.0.0.1:19001` |
| Isolated OXP API | `127.0.0.1:19081` |
| Shared mediation audit HTTP | `127.0.0.1:18182` |
| New authenticated gateway / health | `18820` / `127.0.0.1:18821` |
| New TLS+JWT middleware | `15091` |
| Ungated moderator native forward | `18830` |
| Distinct ungoverned OTLP/HTTP receiver | `19318` |

Gateway/middleware are host-reachable for Docker default-bridge supervisors and authenticate
their callers. The moderator forward and OTLP receiver are unauthenticated development surfaces
published on all host interfaces for cross-bridge reachability. Run on a trusted local host with
appropriate firewall restrictions, not an untrusted shared network. No client disables TLS
certificate verification. The reference's `18800/18801`, `15090`, `18443`, `5174` and `18090` are
not used by the new default profile.

Generated private state is `.local/openshell` (`NOA_OPENSHELL_STATE_DIRECTORY` override). Official
gateway certificate generation supplies mTLS trust and an Ed25519 signer. The same authenticated
middleware service first starts with an empty sandbox map and inactive gate, enabling gateway
discovery without granting a caller. The controller then creates deny-all staging sandboxes,
binds actual gateway UUIDs to canonical NOA identities, installs inspected policies and releases
the native processes behind an inactive business gate. Exact allowlisted MCP discovery methods
may initialize before business activation; they are authenticated protocol control, not CF
authorizations. Application readiness and physical qualification must pass before business calls
can be admitted. Keys and gateway Docker access never reach NOA.
The CLI receives only its own client credential bundle, not the signer.

MCP protocol discovery, bodyless GET event streams and DELETE session cleanup are explicitly
allowlisted control traffic, not business authorizations. `tools/call` always requires CF.
The demo-only tool receipt observes `tools/call` at the actual native `MCPServer`; it neither
changes tools nor implements enforcement. Ingress tunnels retain a bounded five-minute idle
timeout so quiet model turns are not cut off after 30 seconds.
Required `depends_on: {condition: service_healthy}` dependencies start before their callers;
all dependency replicas must qualify before dependent processes are released. Cycles, optional
dependencies, restart propagation and other dependency conditions are rejected explicitly.

The demo selects NOA's existing `HTTP_CA_FILE` configuration using OpenShell v0.1.6's
supervisor-provided public CA bundle. This keeps certificate verification and the native
HTTP client's trace-carrier hook enabled; the adapter does not fabricate activity IDs.
OTLP base endpoints admit only their standard traces, logs and metrics POST paths on the
distinct telemetry host. Native Observe logs are required for CF/OXP content context.

The launcher reuses the unchanged shared Docker `bootstrap/provision.py` flow. It provisions
the exact MAS, canonical agent/provider IDs and the actual registered MCP server ID once,
then retains its receipt and generated CE config under `.local/openshell/provisioning`.
It does not adopt the older `ce/mas-id` file or infer ownership from display names. An ambiguous
creation response requires explicit `recover_mas_id=<exact-created-id>` for that owned operation.
Only the workload references are projected for OpenShell: the moderator runs as `noa` and
browser ingress has no separately governed caller. Logical `noa-*` names remain verification
labels, never replacements for canonical IDs in CF or audit records. Both provisioning
phases complete before activation: render CE artifacts, start CE, associate it with the exact MAS.
There is no runtime CFN registry/name lookup or parallel identity registry.
The controller owns routes, generations, leases, native forwards and scoped retirement.
NVIDIA's gateway retains its native SQLite **lifecycle metadata** only; there is no separate SQLite
observation store, local policy engine, Financial clone, SHADi host dependency or new Explorer.
The existing shared PostgreSQL journal remains debug evidence, not the decision backend.

Switching removes only a previous NOA path whose Compose project/source-file/working-directory
labels match this checkout. Shared CF/OXP services and volumes remain. `down` retires this
installation's sandbox/controller path, UI and gateway; it retains shared platform data and trust.

## Verification

The driver requires real native sessions/events and exact trace **and span** resolution in OXP,
real CF decisions, full moderator/specialist/MCP/model ALLOW flow, A2A/MCP content denial,
independent agent/tool execution receipts, concurrent session/request correlation, and CF/middleware
outage plus fresh recovery. No blocked request is replayed. An LLM refusal to delegate is not an
A2A enforcement pass. Missing native evidence fails qualification.

The full chat flow must cover all ten configured business routes. Concurrency uses two native
`HttpA2AMessenger` requests with exact specialist execution counts, rather than asking the model
to repeat a complete tool fan-out. Content-denial probes use the same existing native clients.
Outages have a positive control and fresh recovery on the same model route, with independent
receiver receipts; recovery waits for the controller's genuine activation lease.

LLM denial additionally needs an independent receiver-owned counter. For a controlled model HTTP
upstream or a provider exposing that receipt, `NOA_OPENSHELL_LLM_RECEIPT_URL` must return
`{"instance_id":"stable-receiver-instance","count":42}`. A positive control must increment it;
the blocked request must leave it unchanged. Do not point it at a proxy journal/SDK counter.
Without that receipt, the driver records the missing LLM qualification and does **not** mark the
complete suite passed. Native completed model spans/HTTP response observations can establish
separate real-provider ALLOW evidence; they do not prove zero provider requests on denial.

The qualification-only [receiver fixture](../../../../tests/integration/fixtures/llm_receipt.py)
can provide this independent counter while forwarding to a real provider with verified HTTPS.
Its environment retains the original provider URL/key; only the sandbox's configured model URL
is pointed at the fixture. Model and receipt listeners are separate. Restore the normal model
route after testing. The fixture is not a policy engine or a normal demo dependency.

Evidence is written under ignored `integration-results/noa/openshell-*/evidence.json`, including
failures. Authorization/response journal entries are best effort and not independent execution
receipts. Response callbacks never prove guaranteed client delivery. Offline tests and successful
startup are not production semantic CF/CE or live NOA qualification. Live evidence is recorded
separately below.

### Local qualification (2026-11-05)

The branch integrates main `afb0605` and passed the complete controlled suite against real
CF/OXP: ten-route flow, concurrent native A2A, A2A/MCP/LLM content denial, selected raw-TCP and
alternate-path probes, middleware/CF outages and fresh recovery. The full flow produced 21
authorizations, 21 linked responses and 272 native spans. Independent receiver counts stayed
unchanged for denied and outage calls and increased for allow/recovery controls. Local evidence
is `integration-results/noa/openshell-e3cba7afa65b42709c2a509b527184e2/evidence.json`.
A separate direct-provider run also covered all ten routes with HTTPS LLM observations.
Later main `8aa6a5a` (Kubernetes naming and Envoy renewal-probe fixes) was integrated before
publication; the complete Go race suite and 570 Python tests passed again (five opt-in skips).
That rerun is offline regression evidence, not a new Kubernetes or performance qualification.

This is development evidence on an ARM64 Docker host, not a performance/SLO or release sign-off.
CF/OXP still use AMD64 images here. An earlier burst of two complete model fan-outs hit the
unchanged two-second CF deadline and failed closed; that stress profile is not qualified.
Earlier failed runs remain recorded, including harness corrections and resource-pressure issues.
Live Kubernetes qualification was not run; its offline regressions remain separate.

## Scope

Only exact configured A2A sends, MCP `tools/call` and model HTTP requests are governed. MCP
initialize/discovery/ping are protocol control. Telemetry has its own host/port outside business
selectors. HTTP/2/3, gRPC/SLIM, opaque TLS, `tls: skip`, unselected endpoints and WebSocket frames
are excluded. No universal non-bypassability or guaranteed-audit claim.

The [pinned middleware specification](../../../../docs/specs/openshell-middleware.md) owns auth
and contract details. [ADR 0045](../../../../docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md)
still excludes LLM from December's denominator; the
[dated amendment](../../../../docs/decisions/0046-proposed-december-llm-http-coverage.md) is Proposed,
not Accepted. SHADi scope is unchanged.
