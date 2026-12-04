<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA Minikube validation

**Deployment migration note — 2026-11-26:** dated OXP runs below preserve the
versions and worker topology exercised at the time. The CF #139/SCOPE defaults
now use `ioc-analytics-api`, normalization only and the event exporter. Retired
worker/MCE observations are historical, not current startup requirements. See the
[current deployment contract](../../../../docs/dependencies.md#scope-cognition-fabric-integration);
these earlier runs do not qualify live behavior after this migration.

[Back to the run guide](../README.md)

Dated sections preserve the architecture, commands and results of each named run.
Earlier local journal/database and gateway evidence does not describe the current
direct-CFN runtime. These are native `make demo`/backend campaigns, not validation
of the generic setup CLI. Current commands and prerequisites are in the run guide.

## Public OpenShell Make launcher (2026-11-13)

The public `make demo name=noa adapter=openshell infra=mini-kube` path now owns
native application images, bootstrap, attachment, readiness, inspection,
verification and retirement. This is separate from the earlier generic backend
campaign below. It used the same isolated containerd/Calico profile, pinned
OpenShell v0.1.6 and Agent Sandbox v0.1.1, real CFN/OXP/CE revisions and approved
HTTPS model provider described below.

Public bootstrap produced a complete six-role canonical owner artifact and CE
policy. The final public `action=up` reused that artifact and completed with five
actual sandbox/supervisor pairs, routing-only caller and UI. The five source
Deployments stayed at zero replicas throughout; an explicit Deployment annotation
declares their desired native count. Native grants and the mounted immutable
registry must match current canonical member/provider IDs before ingress starts.

Public `action=verify` passed all 14 cases twice, including after the Service
lifecycle correction: complete NOA flow, concurrent A2A,
A2A/MCP/LLM ALLOW/BLOCK, direct TCP/alternate-route denial, middleware and CFN
outages, same-route controls and fresh recoveries. Independent execution receipts
and exact CFN readback verified 68 selected records per campaign, 136 total. The application-only
model receiver forwarded allowed requests to the actual HTTPS provider; analysis
workers retained their own provider configuration. These are selected inspected
HTTP routes, not direct opaque HTTPS interception or production qualification.

Live checks caught and corrected retained custom ServiceAccount aliases during
Helm upgrade and the MCP registry's valid `routes: null` representation. Both
ServiceAccount aliases explicitly select `default` for OpenShell sources, with
API-token automount disabled; the planner's containment checks are unchanged.
Lifecycle review also corrected adapter-mismatched `down` and transitions after
completed retirement. Full-suite testing caught and corrected a native Python
module name collision with the existing integration package.

A final public `down` → `attach` cycle retired all ten native Pods and created
ten fresh Pods with the same canonical artifact and source UID. Fourteen existing
CF/OXP/gateway/credential resource UIDs remained unchanged. Sandbox-owned workspaces
and session credentials follow native sandbox retirement. The five source
Deployments remained stopped. Focused `mcp-verify` then passed ALLOW/BLOCK and
read back its three exact CFN records. Consolidated independent CFN readback
retained all 345 selected records across the three earlier backend campaigns,
both public full campaigns and the final MCP run.

This cycle exposed Helm merging original Service selectors/ports into retained
native steering. Helm now preserves verified controller routing, and completed
`down` restores the owned original Services only after native cleanup and source
Pod absence. Foreign or mixed steering is rejected; interrupted cleanup resumes
from a journal tied to the original source and binding UIDs.

`make build` and `make test` passed: all Go tests and 661 Python tests, with five
declared skips. Public `doctor`, `images`, `config`, `status`, `logs` and
`execution-containers` passed;
the public render contains no Secret resources or configured model credential.
Source review found no remaining actionable issue. No decision timeout, activation
lease, TLS/JWT requirement or containment check was relaxed.

The full campaigns are retained locally in
`integration-results/noa-mini-kube-openshell-c67a6c8a319f48dd9c8cf5bd842dbc75/evidence.json`
and `integration-results/noa-mini-kube-openshell-afc1e88a1371429ca5494b41eccf6680/evidence.json`.
Final MCP evidence is in
`integration-results/noa-mini-kube-openshell-6b0147931598416f9687d4157f4ce855/evidence.json`.
Launcher logs, image provenance and source/PVC/credential UID proofs are under
`integration-results/noa-minikube-47d6fca-20261112/public-launcher-*`.

## Envoy protected deployments qualification (2026-11-19)

The Envoy-only PR #396 passed the public NOA `action=verify` suite in both
Docker Compose and Kubernetes/Minikube with real configured CF/CE/OXP and model
services.

| Required live evidence | Docker Compose | Minikube |
|---|---|---|
| UI, moderator and all three specialists, with MCP/model calls | PASS; 266 Observe spans | PASS; initial flow and both recovery flows |
| A2A content BLOCK and independent destination execution checks | PASS | PASS |
| MCP SDK neutral ALLOW and two content BLOCK cases | PASS | PASS |
| Model SDK neutral ALLOW and credential-export BLOCK | PASS | PASS |
| CFN unavailable, fail-closed and restored operation | PASS | PASS |
| OXP unavailable, request-correlated hold and restored operation | PASS | PASS |
| Independent persisted CFN audit readback | PASS | PASS |

Both public verifiers exited zero. Native final evidence is
`noa-mini-kube-2ac7555b836942faad8d78df2a092692`; all six physical bindings finished
`Active` and `Qualified=True`, with empty unsupported coverage. The routing-only
caller reports `mediated: 0, operationalOnly: true`. Native required application
cases passed; the verifier also preserves a preliminary moderator refusal that
does not count as a successful policy BLOCK. The subsequent controlled delegation
was blocked without executing the concierge.

Docker final evidence comprises `noa-clean-aeac4cf6-b1e2-4c0d-beeb-7cddfae7b976`,
`noa-enforcement-2c5ce7cf-0ba6-4254-99c8-9b023aa51ebf`,
`noa-sdk-events-8cfeef81-089c-4c40-a74d-11a9c9614a31` and
`noa-cfn-audit-81e2e28b20bb4a03bf42332356ba4467`. Detailed logs remain local under
`integration-results/pr396-envoy-green-20261119`; credentials and raw model data
are not committed. Earlier failed attempts are retained rather than relabelled.

The fixes exercised native provider TLS origination with exact SNI/SAN and CA
verification, active SDS roots, fresh TLS handshakes on destination-specific
inbound chains, and strictly bounded native RBAC before terminal BlackHole chains.
The actual moderator proxy's persistent Kubernetes API connections fell from 23
to one after sharing the activation poller across identical HCM configurations.
Reference closure, API-error revocation, the 30-second maximum lease and revision
anti-replay checks remain enforced. Real pinned-Istio ABI qualification passed.
Docker exercised authoritative Compose-file inheritance, preserved environment,
platform and readiness, and canonical physical-container recovery. Its operator
uses the packaged Docker 29.5.2 CLI/Compose 5.1.4 reference-preservation build gate.

This was an isolated local ARM64 laboratory with some published AMD64 application
images running through emulation. Both final runs used an explicit 10-second CF
decision budget; the product default was not changed. Native Kubernetes was 1.35.1
with containerd, Calico, administrator-selected CNI 1.0.0 and pinned Istio 1.30.2;
analysis workers remained enabled. Existing canonical identities were retained.
The updated demo model policy was applied through the existing owner attachment/
refresh paths, preserving original bootstrap receipts. Native and Docker stacks
were run separately to avoid resource contention.

These passes establish this local Envoy matrix. Integrated production qualification,
native AMD64 hardware, arbitrary CNIs/protocols and universal DLP remain separate.
The model demo rule recognizes contiguous 13–16-digit cards or fully grouped card
formats; arbitrary partial grouping is outside its scope. The bounded rule avoids
mistaking LangChain UUID metadata for a card without altering SDK events or IDs.

## Remaining demo qualification

The [local deployment run on 2026-10-26](../../../../deployments/README.md#local-deployment-validation-2026-10-26)
uses a CF contract fixture and remains separate from the real CF/OXP NOA evidence above.

| Check | Remaining evidence / limit |
|---|---|
| Public verification coverage | Envoy `verify` covers its declared A2A/MCP/model paths and CFN/OXP recovery, as qualified on 2026-11-19 above. OpenShell `verify` adds selected HTTP/1.x model routes, independent receiver counts and opted-in outages; `mcp-verify` is narrower. The 2026-11-13 public campaigns above retain their exact evidence scope. |
| Further lifecycle variants | The dated campaigns record shared identities, bootstrap, external-YAML attachment and replacement-ID watcher cycles for both adapters. The public OpenShell launcher also passed retirement/reattachment with retained platform state. Management UI form interactions and fresh standalone CE administration remain separate. |
| Activity correlation | Native Envoy span/event references passed with real execution receipts. The CFN tracing RPC and broader distributed-trace contract remain outside scope. |
| Broader availability | The current launcher provisions the qualified capacity and bounded collector retry defaults. Node/data recovery and complete adapter campaigns passed. Universal cold-start or long-running availability remains unqualified; earlier context races, telemetry loss and resource failures remain preserved evidence. |
| Native AMD64 full demo | Run real CF/OXP NOA on native AMD64 hardware. Captured CI at `f47395f5` has 33 successful and two skipped checks, including both architectures' image builds and Envoy ABI plus controlled integration suites; these do not establish a native AMD64 full NOA run. |

Published enforcement-image acquisition remains outside this local-image pass. Emulated amd64-only demo applications on ARM64 do not qualify native AMD64 runtime behavior.

## Preflight checks

```sh
make demo name=noa adapter=envoy infra=mini-kube action=config
make demo name=noa adapter=envoy infra=mini-kube action=doctor
```

Rendering does not apply manifests or expose credential values. Envoy startup checks
the current Linux plugin against the exact pinned Istio binary and gateway binary.
Automatic startup waits for current canonical identities, qualified physical
participants and unexpired operator grants, together with application readiness.
OpenShell additionally qualifies the actual native sandbox/supervisor
instances and keeps the five source Deployments stopped.

## Live acceptance checks

After startup, with the matching adapter:

```sh
make demo name=noa adapter=envoy infra=mini-kube action=verify
# Requires the independent model receiver configured in the run guide:
NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true make demo name=noa adapter=openshell infra=mini-kube action=verify
# Focused MCP and CFN readback without model/outage checks:
make demo name=noa adapter=openshell infra=mini-kube action=mcp-verify
```

| Adapter | Required evidence |
|---|---|
| Envoy ALLOW | All three specialists execute; governed A2A, MCP and model decisions match native Observe trace/span references; MCP/model native pre-call events are present; real provider TLS origination must be qualified |
| Envoy BLOCK | Controlled specialist delegation is blocked without executing the target; real native SDK MCP and model clients independently exercise ALLOW/BLOCK policies |
| Envoy CFN outage | The first governed model/A2A/MCP boundary fails closed and no protected specialist executes; CFN is restored in `finally`, followed by a fresh fully governed ALLOW |
| Envoy OXP outage | An exact request marker and canonical audit identity prove BLOCK/DEGRADED with upstream NOT_CALLED while OXP is stopped; independent specialist counters stay unchanged; OXP is restored in `finally`, followed by a fresh fully governed ALLOW |

The Envoy driver independently reads the selected run records from CFN and checks
current binding identities, generations, runtime gates and coverage. Supported
bindings require `Qualified=True`, `Active` and current physical grants. The full profile rejects
all unsupported coverage, including opaque HTTPS and identity-only members. The explicit routing-only
caller reports zero business routes with `operationalOnly: true`; UI ingress remains an operational
capability. Diagnostic coverage inspection can still describe older partial profiles, which cannot
pass this full campaign. These are current verifier requirements, not a new live pass claim.
Normal verification requires no increase in `ioc.audit_cfn_dropped_total` and
empty final queues (`ioc.audit_cfn_queue_depth=0`). Delivery failures during the
controlled CFN outage may increase; audit reachability does not gate activation.
Model refusal alone is not a successful policy test. Failed attempts retain evidence.

On outage, the native application's error response can omit `session_id`. The
driver then requires a unique request marker in the captured audit body, a
fail-closed CF degradation with upstream `NOT_CALLED`, and the exact native
trace/span in OXP. It reads the actual published session ID, rejecting ambiguous,
redacted or truncated evidence; it never derives a session ID from a trace ID.
CFN restoration runs in `finally`.

## A2A JSON response qualification

**SDK output transition — 2026-12-03:** this profile now defaults to
`A2A_RESPONSE_ENABLED=false`. The campaign below describes the legacy response
path; it does not qualify the new SDK `agent.output` path. Migrate the response
policies and qualify this profile with a compatible CE before enabling it. See
[configuration](configuration.md) and the
[review fixes](../../../../docs/validation/a2a-response-final-review.md#fixes--2026-12-03).

Run `make demo name=noa infra=mini-kube adapter=envoy action=response-verify`
after deploying the current native Envoy artifacts. The focused campaign runs
the real NOA HTTP A2A client in the moderator and verifies four outcomes: request
and response allowed; request blocked before specialist execution; response
blocked after specialist execution; and response allowed after policy restoration.
It compares independent specialist execution counters, client HTTP/body results,
and separate linked request/response audit records read from CFN. An admitted
native call has two request and two response observations: moderator outbound
and specialist inbound. Each response must link to its own request audit ID,
with unique response spans. An outbound request denial has exactly one request
record and no response record. This campaign requires both physical gates enabled.

The response-deny case temporarily adds a canonical pair-scoped JSON content
rule to `demo-configs` and restarts the existing CE. A `finally` block restores
the original policy, including on failed qualification. The evidence records
both declared and running CE image identities before and after; image changes
fail the campaign. This command leaves CFN/CE binaries and contracts unchanged.
Configuration/unit-test success does not establish live native qualification.
The response profile is bounded, uncompressed JSON; SSE, compression, trailers
and other unsupported response envelopes fail closed.

## Native response qualification — 2026-11-27

The isolated `ioc-noa-response-containerd` profile passed the four real NOA
request/response cases twice, including a repeat with the final operator and
node-guard images. Each allowed request had two physical request records and
two separately linked response records. Response BLOCK followed one specialist
execution and returned only the safe denial; request BLOCK caused no specialist
execution. The original policy and unchanged CE image were checked after each run.

The full native campaign also passed the three-specialist flow, five MCP/model
SDK cases, CFN and SCOPE fail-closed outages and fresh recovery calls. Independent
CFN readback verified 98 selected persisted audit records. One preliminary
LLM-sensitive prompt did not produce a delegation and was not counted as a gate
pass; the subsequent controlled delegation exercised the real denial.

Qualification initially refused all bindings because Istio generated
`proxy_100_continue=true`; 23 governed moderator HCMs retained that default despite
the false MERGE. Setting the demo-owned Istiod revision's
`ENABLE_100_CONTINUE_HEADERS=false` produced safe active dumps. The final six Pods
had 140 governed HCMs with forwarding disabled and six qualified bindings.
Request-only native deployments retain their previous HCM behavior; response
qualification uses the actual immutable proxy setting, not the operator's flag.

The profile uses Kubernetes 1.35.1, containerd 2.2.1, Istio 1.30.2 and Calico with
a verified `1.0.0` CNI chain. The old Docker/CRI profile was preserved: cri-dockerd
does not supply the Pod UID required by the guard. No identity or containment
check was relaxed. CFN and Demo CE remained the existing `2026-11-24-a5d8370`
images, with registry digests respectively
`0dcd0bd90a6ddd957406c019de5fdf5cba54cbe4de3a252b57dd99cf1b5cd19c` and
`2fa403cc069dbad0c262dafc4cbce2e8f54184a95b5f86b7943f2b1794a09e3d`.
The policy changes use NOA JSON; CF code, contracts and images were not modified.

Evidence under `integration-results/`:

- Full native campaign: `noa-mini-kube-cbee13fbe2d84639bbcbb23fc69bc62c/evidence.json`.
- Final two-hop response campaign: `noa-mini-kube-response-gates-d73dc09982cc41ee8fc9ddd19f46cfdd/evidence.json`.
- Initial response campaign: `noa-mini-kube-response-gates-e860f21a1fbb41848a858c5b9deea01d/evidence.json`.
- Active HCMs, refused unsafe settings, image identities and final grants:
  `noa-response-fixes-20261127/`.

These are local JSON qualifications, not streaming, general CNI or production
publisher qualification. The controlled raw-socket barrier remains a separate
test of zero bytes while the response decision is held.

## Evidence output

```text
integration-results/noa-mini-kube-<run-id>/evidence.json
integration-results/noa-mini-kube-response-gates-<run-id>/evidence.json
integration-results/noa-mini-kube-openshell-<run-id>/evidence.json
```

Inspect the top-level `passed`, each successful case and any failed preliminary
attempts before citing a run. Exact image digests remain in `demo-images` and the
operator release bundle. Configuration/unit tests do not establish live behavior.

## Coverage limits

The current automatic Envoy profile governs A2A, MCP tool-call and inspected provider HTTP
routes. Native NOA setup derives explicit verified TLS origination from the real configured HTTPS
provider, with exact SNI/SAN and system CA validation; its upstream cluster must qualify before
business admission. Opaque application HTTPS remains blocked. Full native verification requires
model SDK ALLOW/BLOCK, native pre-call references, CFN/OXP outages and fresh recovery; it cannot
pass by excluding LLM operations or accepting partial coverage. UI ingress remains operational.
OpenShell governs selected inspected HTTP/1.x A2A/MCP/model egress with independent
execution counters; browser ingress, opaque TLS and other protocols remain outside
its coverage. Its native qualification is recorded in the 2026-11-13 campaigns above.
Development CF plaintext exceptions are explicit; policy and audit share the same
CF connection. There is no proxy journal service. Production identity, general bypass
resistance and semantic CASA remain outside this evidence. The scoped eBPF MCP
init guard and the named campaigns' Calico policy checks establish only their
measured boundaries; they do not qualify arbitrary CNIs or production deployments.
The current protected native profile requires its qualified node-guard DaemonSet and trusted proxy
supervisor (ADR 0049); earlier dated campaigns above retain their own platform scope.
The full analysis
workers are configured by default; runs with `NOA_K8S_ANALYSIS_WORKERS=false`
qualify enforcement only, not the omitted analysis pipeline.
