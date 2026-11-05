# NOA on OpenShell

OpenShell is a third adapter profile for the existing NOA demo, not a second backend.
It keeps NOA's native HTTP clients and Observe instrumentation; no enforcement SDK or NVIDIA
source patch is added to the agents.

## Run

Follow the [normal NOA setup](../README.md), using the same CF and NOA `.env` files:

```sh
make demo name=noa adapter=openshell infra=docker action=doctor
make demo name=noa adapter=openshell infra=docker action=up
make demo name=noa adapter=openshell infra=docker action=status
make demo name=noa adapter=envoy infra=docker action=up
make demo name=noa adapter=shadi infra=docker action=up
make demo name=noa adapter=shadi infra=docker action=down
```

Use the currently selected adapter for `down`. Switching profiles retains the shared CF/OXP,
PostgreSQL, mediation core and Explorer. `down` retires adapter/workload resources, not platform
data. No `down -v`, database reset or per-flavor CF project is needed.
The existing controller can recreate shared audit/core containers when applying a generation;
their volumes are retained. Shared backend does not mean a zero-downtime switch.

The normal ports remain: Chat UI `18090` (`NOA_UI_PORT` override), Explorer `18091`
(`FRONTEND_PORT` override), audit HTTP `18082`, CF management/UI `9000`/`9001`.
Use `images=local|pull` and `build=false` exactly as with the other flavors. Local private-module
builds require `GITHUB_TOKEN`; published private application/CF images require registry access.

## Shared Boundary

One protected `.env`, canonical onboarding directory `.local/automatic`, controller state and
Compose project serve all three flavors. `DEMO_CANONICAL_IDENTITY_FILE` retains the canonical
artifact across switches; only `RUNTIME_IDENTITY_FILE` is projected for OpenShell's five native
workloads. A browser ingress caller is not fabricated as an enforced sandbox.
This demo requires its owned complete provisioning receipt. External-identity `attach` is
not supported for OpenShell and is rejected before changing the platform or owner file.

The common launcher owns CF/OXP startup, CE registration, image policy and shared services.
`bootstrap/platform.sh` and `bootstrap/provision.py` are reused. The small
`scripts/demos/noa_openshell.py` helper only prepares NVIDIA trust, projects existing IDs and
starts/stops its gateway. `.local/openshell` contains native gateway state and credentials, not
another installation env, CF stack, audit store or Explorer.

The adapter translates authenticated middleware calls into the same Go
`mediation.Service.Authorize`. CF client, capture/redaction, journal, controller reconciliation,
PostgreSQL, read APIs and UI remain common. OpenShell-specific code is limited to middleware
mapping/authentication and native sandbox/policy lifecycle.

On first use, the profile enables mTLS for the common journal. Later flavors retain that trust.
Complete existing operator-owned journal credentials are validated, not silently replaced.
Native application TLS uses NOA's existing `HTTP_CA_FILE` setting and the supervisor CA bundle.
Server certificate verification stays enabled.

## Native Resources

The profile pins unmodified [NVIDIA OpenShell v0.1.6](upstream.json). Its gateway uses `18820`
(health `18821`), middleware `15091`, moderator forward `18830`, and shared telemetry `19318`.
These are development surfaces on a trusted local Docker host; the forward and telemetry ports
are unauthenticated and require appropriate host firewall restrictions.

The shared controller provisions the moderator, three specialists and MCP server as native
sandboxes. It binds actual sandbox UUIDs to canonical IDs, installs exact inspected routes,
qualifies readiness and grants bounded activation leases. App containers receive no gateway
signer, control credentials or Docker socket. Gateway Docker access stays in the trusted boundary.

## Verification

```sh
NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true make demo name=noa adapter=openshell infra=docker action=verify
```

Coordinate this explicitly: verification briefly interrupts the **shared** CF and the owned
middleware. It requires exact native activity references in real OXP, CF decisions, independent
execution counts, concurrent correlation, denials and fresh outage recovery. Missing evidence
fails the run; a label or HTTP refusal alone is not a non-execution proof.

LLM denial additionally requires an independent receiver counter via
`NOA_OPENSHELL_LLM_RECEIPT_URL`, returning `{"instance_id":"stable-instance","count":42}`.
The [receiver fixture](../../../../tests/integration/fixtures/llm_receipt.py) can forward to a real
provider with verified HTTPS; restore the normal model URL afterward. Without this counter,
a real-provider ALLOW can be demonstrated but the complete non-execution suite cannot pass.
Evidence is retained under ignored `integration-results/noa/openshell-*/evidence.json`.

### Qualification History

Before common-stack consolidation, the 2026-11-05 controlled real CF/OXP run
`openshell-e3cba7afa65b42709c2a509b527184e2` passed ten business routes, focused concurrent A2A,
A2A/MCP/LLM denial, selected bypass probes and middleware/CF outage recovery. Its full flow had
21 authorizations, 21 linked responses and 272 native spans. A separate direct-provider HTTPS
positive flow passed. Those named results describe the earlier topology, not a new qualification
of consolidated-stack switching. Current regression and continuity results are tracked separately.

The subsequent common-stack check retained all original 1,166 audit rows. Synthetic schedule/MCP
tasks passed in Envoy and again in the restored five-sandbox OpenShell profile; the latter stored
10 CF allows and 10 linked responses (A2A/MCP/LLM) in the same database. CF/OXP/Explorer container
IDs and all persistent volumes stayed unchanged; the common audit/core containers were recreated
by the existing lifecycle. Evidence: `integration-results/noa/shared-backend-continuity-20261105/`.
The SHADi live switch is incomplete on this host: Docker metadata reads exceeded its unchanged
three-second controller budget. Go race and offline three-flavor regressions passed; this is not
a new claim that the full live SHADi or OpenShell outage suite passed after consolidation.

This is development evidence, not production or release/SLO acceptance. Two complete concurrent
model fan-outs previously exceeded the unchanged two-second CF deadline and failed closed;
that stress profile is not qualified. Earlier failed runs remain recorded. Live Kubernetes
qualification is separate and was not rerun for this Docker integration.

## Boundaries

Only configured HTTP/1.x A2A sends, MCP `tools/call` and model requests are governed. Browser
ingress, telemetry and exact MCP discovery/control methods are not CF-authorized business calls.
HTTP/2/3, gRPC/SLIM, opaque/skip TLS, WebSockets and response enforcement are excluded.
Response callbacks are best-effort observations, not guaranteed execution or client delivery.
MCP services are limited to one replica: native ingress tunnels do not provide session affinity.
The controller rejects replicated MCP services before provisioning; no session router is added.
Audit is asynchronous/best effort, and selected sandbox probes are not universal non-bypassability.
[ADR 0046](../../../../docs/decisions/0046-proposed-december-llm-http-coverage.md) remains a
Proposed LLM release-scope amendment.
