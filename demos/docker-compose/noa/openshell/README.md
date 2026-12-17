<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA on OpenShell

OpenShell is a third adapter profile for the existing NOA demo, not a second backend.
It keeps NOA's native HTTP clients and Observe instrumentation; no enforcement SDK or NVIDIA
source patch is added to the agents.

## Run

Follow the [normal NOA setup](../README.md), using the same CF and NOA `.env` files.
The pinned CFN schema supports middleware authorizations and linked response observations
(CFN PR #78). The proxy delivers them directly to CFN, and the opt-in verifier reads
persisted records by native activity trace. The controlled ingestion run and the host limitation
below describe the 2026-11-10 attempt. Subsequent [NOA Minikube](../../../mini-kube/noa/docs/validation.md)
and [example-mas Docker](../../example-mas/validation.md) campaigns qualify their named native flows
on compatible hosts; they do not establish this Docker NOA profile's complete current release matrix
or close production/release acceptance (`hck.2`).
There is no proxy database or local audit fallback.

```sh
# Set proxy.adapter to openshell in the YAML.
ioc-proxy-cli doctor -f demos/docker-compose/noa/ioc.yaml
ioc-proxy-cli up -f demos/docker-compose/noa/ioc.yaml
ioc-proxy-cli status -f demos/docker-compose/noa/ioc.yaml
# Set proxy.adapter to envoy in the YAML.
ioc-proxy-cli up -f demos/docker-compose/noa/ioc.yaml
```

Use the currently selected adapter for `down`. Switching profiles retains shared CF/OXP
services and data. `down` retires adapter/workload resources. Existing volumes remain
untouched. Switching adapters does not guarantee zero downtime.

The normal ports remain: Chat UI `18090` (`NOA_UI_PORT` override), CF management/UI
`9000`/`9001`.
Use `DEMO_IMAGES=local|pull` and `DEMO_BUILD=false` exactly as with the other flavors. Local public-module
builds require no token; published private application images still require registry access.

## Shared Boundary

One protected `.env`, controller state and Compose project serve both adapters.
`DEMO_CANONICAL_IDENTITY_FILE` and `RUNTIME_IDENTITY_FILE` select the same owner YAML/JSON
across switches. The controller rereads that file, applies the generated exact workload-reference
projection and binds the five actual native sandbox UUIDs. The canonical `noa` caller is explicitly
omitted; the canonical `noa-moderator` workload maps to native service `noa`. MAS/member/provider
IDs never change. No sandbox is invented for browser ingress.

`mas.mode: register` provisions once into `.local/automatic` and retains its complete ownership receipt.
The controller verifies its identity and MAS hashes before planning and again before activation.
`mas.mode: existing` starts the platform without creating MAS/member records. Supply the same complete
canonical artifact used by Envoy, including the caller, moderator, three specialists, MCP
server and provider. IDs are opaque strings, not required to be UUIDs. The owner supplies their
CFN existence and membership; attachment never queries CFN to resolve them.

```sh
# Set mas.mode to existing in the YAML first.
# Set proxy.adapter to openshell in the YAML.
ioc-proxy-cli up -f demos/docker-compose/noa/ioc.yaml
DEMO_IDENTITY_FILE=/absolute/identities.yaml ioc-proxy-cli app register-ce -f demos/docker-compose/noa/ioc.yaml
# Associate this CE with the exact existing MAS in the CFN UI.
DEMO_IDENTITY_FILE=/absolute/identities.yaml ioc-proxy-cli app attach -f demos/docker-compose/noa/ioc.yaml
# Set proxy.adapter to envoy in the YAML.
ioc-proxy-cli up -f demos/docker-compose/noa/ioc.yaml
```

External attachment renders CE inputs into `.local/external`; it neither requires nor edits a
bootstrap receipt. Owned `.local/automatic` artifacts remain protected, including when attaching
to another MAS. Invalid/incomplete input fails before image, platform, credential or owner-file
mutation. `DEMO_IDENTITY_FILE=... ioc-proxy-cli app register-ce -f demos/docker-compose/noa/ioc.yaml` can prepare the CE before sandbox attachment.

Replace external YAML atomically. The controller revokes the active grant, creates a fresh
physical generation and qualifies its UUIDs/policies before activation. Missing/invalid input,
unexpected UUIDs or incomplete observations keep admission closed. Update CE inputs with
`app register-ce` (or `up`/`attach`) when changing canonical IDs; the demo CE loads its policy
once and is recreated using its input digest. This step does not create registry identities or
infer a CFN association. CFN-only changes are not watched; reflect them in the owner artifact.

The common launcher owns CF/OXP startup, CE registration, image policy and shared services.
It supplies demo-owned platform stages, registration and CE inputs to the installed
`ioc-proxy-cli` CLI. Legacy completed provisioning receipts remain available for
verified attachment. The small
`scripts/demos/noa_openshell.py` helper only prepares NVIDIA trust, validates canonical input and
starts/stops its gateway. `.local/openshell` contains native gateway state and credentials, not
another installation env, CF stack, audit store.

The adapter translates authenticated middleware calls into the same Go
`mediation.Service.Authorize`. CF client, capture/redaction, direct CFN audit delivery
and controller reconciliation remain common. OpenShell-specific code handles
middleware authentication and native sandbox/policy lifecycle.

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

The 2026-12-10 Docker run used four vCPUs, 6 GiB of RAM and 6 GiB of swap for
CF/SCOPE and the five NOA sandboxes. With swap disabled, the Linux OOM killer
terminated ClickHouse during the concurrent A2A check. The passing run used
`CE_CONTEXT_WAIT=2300ms` and `CF_ENFORCEMENT_TIMEOUT=2800ms` in the NOA
installation environment. This leaves time inside the 3-second middleware and
4-second supervisor deadlines. The two A2A calls overlapped for 3.24 seconds.

```sh
NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true ioc-proxy-cli app verify -f demos/docker-compose/noa/ioc.yaml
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

Earlier external-identity campaigns used the former local-audit architecture;
they do not qualify current lifecycle behavior after direct CFN delivery. The
controlled ingestion run below does not replace a complete native Docker NOA campaign.

### CFN ingestion qualification (2026-11-10)

`TestCFNMiddlewareAuditLive` passed against an isolated real CFN image
`sha256:3712411ecbbddd0a2cb3e52d1de7984800691490184c5423704c54d32eb6657c`
and fresh CF-owned storage. Four controlled middleware records (ALLOW, BLOCK, local
validation rejection and linked response) received matching committed receipts and were
independently read back with identical protobuf contents. An identical retry retained one row.
The records explicitly identify themselves as controlled ingestion probes; their activity and
sandbox IDs are not evidence of native execution. Evidence:
`integration-results/openshell-cfn-live-20261110/cfn-ingestion-evidence.json`.

The full native NOA/OpenShell campaign could not start: the local Docker Desktop kernel lacks
`CONFIG_SECURITY_LANDLOCK`; OpenShell v0.1.6 requires Landlock ABI v3 or newer. Sandbox admission
was not weakened. No provider prompts were sent. A compatible Linux host is still required to
qualify native authorization/response production, application effects and outage recovery.
The isolated CFN test does not qualify that campaign, CE policy, production or release acceptance.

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
This does not establish a new full OpenShell outage qualification after consolidation.

This is development evidence, not production or release/SLO acceptance. Two complete concurrent
model fan-outs previously exceeded the unchanged two-second CF deadline and failed closed;
that stress profile is not qualified. Earlier failed runs remain recorded. Live Kubernetes
qualification is separate and was not rerun for this Docker integration.

## Boundaries

Only configured HTTP/1.x A2A sends, MCP `tools/call` and model requests are governed. Browser
ingress, telemetry and exact MCP discovery/control methods are not CF-authorized business calls.
HTTP/2/3, gRPC, opaque/skip TLS, WebSockets and response enforcement are excluded.
Response callbacks are best-effort observations, not guaranteed execution or client delivery.
MCP services are limited to one replica: native ingress tunnels do not provide session affinity.
The controller rejects replicated MCP services before provisioning; no session router is added.
Audit is asynchronous/best effort, and selected sandbox probes are not universal non-bypassability.
[ADR 0046](../../../../docs/decisions/0046-proposed-december-llm-http-coverage.md) remains a
Proposed LLM release-scope amendment.
