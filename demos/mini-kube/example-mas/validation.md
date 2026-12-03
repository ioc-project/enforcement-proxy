<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Example MAS Minikube validation

**Response authorization update — 2026-12-03:** the response gate now defaults
to disabled while this profile retains its legacy response policies. The dated
response campaign below does not qualify SDK `agent.output` authorization. See
the [current configuration](README.md) and
[review fixes](../../../docs/validation/a2a-response-final-review.md#fixes--2026-12-03).

**Deployment migration note — 2026-11-26:** dated OXP runs below preserve the
versions and worker topology exercised at the time. The CF #139/SCOPE defaults
now use `ioc-analytics-api`, normalization only and the event exporter. Retired
worker/MCE observations are historical, not current startup requirements. See the
[current deployment contract](../../../docs/dependencies.md#scope-cognition-fabric-integration);
these earlier runs do not qualify live behavior after this migration.

Live campaign: 2026-11-13. Source includes main `2354b7d` and the example-guide
integration fixes. The isolated profile `ioc-example-mas-live-20261113` used
Kubernetes v1.35.1, containerd 2.2.1, enforced Calico, Agent Sandbox v0.1.1 and
OpenShell CLI/runtime v0.1.6 on Docker Desktop ARM64. Application and enforcement
images were built from this checkout with `images=local`; published product tags
remain `latest`. The profile had 8 CPUs and 10GiB RAM.

## Live acceptance

The same canonical MAS, two agent IDs, MCP ID and workload references were retained
across every adapter. Automatic onboarding used its protected receipt; external
onboarding used the ignored `config/identities.test.yaml`. Every ALLOW executed the
worker and MCP once. Every BLOCK left both counters unchanged. Actual application
instances remained stable within each check, and committed CFN rows matched the
exact MAS, trace and canonical source/destination IDs.

| Adapter | Bootstrap | External YAML | Local evidence directories under `integration-results/` |
|---|---|---|---|
| Envoy | PASS | PASS | `example-mas-minikube-0a8f28fc282f487b8f022eb22da97e1f`, `example-mas-minikube-f304baf03ccf4592832366e6333157b5` |
| SHADi | PASS | PASS | `example-mas-minikube-630076f9365845c5be633f85da24c3f0`, `example-mas-minikube-197f8771ecce42398d86cdc629bfe8fc` |
| OpenShell | PASS | PASS | `example-mas-minikube-37d3b9cc5dc8477187a561ea76668fa6`, `example-mas-minikube-5826d1e3c3d74079b78ffe8f8d66c5a3` |

OpenShell acceptance additionally required current native leases, exact physical
sandbox/Pod identities, stopped source Deployments, nonroot/capability/volume
checks, committed middleware authorization variants and linked response observations.
The two allowed edges produced four committed rows; the blocked A2A request
produced one. SHADi used native SLIM/IPC. Envoy used controller-generated Istio
routes and qualified its actual Go/Wasm/proxy artifacts, including node checksums
through containerd. Its ABI campaign is separate from the full CFN acceptance above.

For every trace in the table, independent ClickHouse readback confirmed genuine
Observe `a2a.message.sent` events; every allowed workflow also contained
`tool.started`. Per-run `oxp-sdk-events.json` records are stored beside the local
`evidence.json`. These observations exercise the published Observe SDK, collector,
OXP ingestion and real demo CE.

## Updates and recovery

With external OpenShell identities, an invalid MAS ID in the protected ConfigMap
caused the watcher to revoke its grant. A neutral business request returned HTTP
403, with unchanged worker/MCP counters. Restoring the exact canonical input
recovered fresh authorization automatically and retained the same native sandbox
and Pod identities. The recovered ALLOW/BLOCK run is
`example-mas-minikube-75470f36a6b74318865f936de200e916`; the watcher record is
`example-mas-live-openshell-watcher.json`.

A real operator image update exercised administrative-client rotation, old native
sandbox retirement and new physical instance qualification. Canonical identity
revisions remain required during activation. Adapter transitions OpenShell → SHADi
→ Envoy drained prior execution before admitting the target adapter. Completed
OpenShell bindings remain revoked state-ownership records and cannot authorize a
new adapter.

## Scope and retained state

The embeddings worker required an external `AI_GATEWAY_API_KEY`, which was not
supplied. Provider-dependent analysis and model traffic are outside this campaign;
CFN/OXP ingestion, normalization and the demonstrated business edges were exercised.
This is local developer qualification of the declared routes, not general
production containment or arbitrary-protocol coverage.

The profile was stopped after the campaign to run Docker Compose separately.
Its PVCs, CFN/OXP data, provisioning receipt and protected inputs were retained.
The NOA profile was also preserved. Generated identities, private environments,
receipts and live evidence remain ignored and are excluded from the PR.

## SHADi authorization audit regression — 2026-11-18

The existing `ioc-example-mas-live-20261113` profile was recovered without
removing PVCs or changing canonical identities. A stale RabbitMQ Pod in Unknown
state was recreated. Optional OXP analysis workers were disabled through
`EXAMPLE_K8S_ANALYSIS_WORKERS=false`; CFN/OXP, demo CE and the complete example
application remained real services. The public launcher activated SHADi using
the corrected `ioc-rgv5-verifier:20261118` image. Run
`example-mas-minikube-35e48d6a53b04336927639316c215212` passed native SHADi
ALLOW/BLOCK, current Pod execution counters and independent committed CFN readback.

The opt-in `TestLiveActivationRetirementAfterCFAllow` ran as isolated Kubernetes
Jobs against that native CFN. A previously stored activity was first rejected
as a test input because CF now returned BLOCK; it was not counted as a regression
result. With a fresh ALLOW activity from the successful MAS run:

- The original handler, compiled through a Go source overlay, denied authorization
  but failed append validation with `InvalidArgument: authorization alone cannot
  assert application`; the real delivery worker classified and dropped the record.
- The corrected handler received ALLOW for the same activity, detected the revoked
  file lease, returned HTTP 503/deny without an activation proof, and committed
  record `cd7cbd39-e995-4afe-8fa1-c402e0d37411`. Independent CFN HTTP readback
  confirmed ALLOW, `activation_expired_or_replaced`, the authorization link and
  unspecified application/upstream fields.

Ignored manifests, test logs, source/image provenance and actual stored record
are under `integration-results/rgv5-live-20261118/`, including `k8s-readback.json`.
This fault harness uses authenticated-host test input and a controlled file lease
inside a Job. It does not inject a controller/ConfigMap retirement race into the
native SLIM sender or qualify Kubernetes gate-watch timing. The normal MAS run
separately qualifies native SHADi transport without the injected fault. These
local observations are not production or release acceptance.

## Envoy request and JSON response gates — 2026-11-27

The isolated `ioc-example-mas-response` profile qualified the unchanged Sample
application with Kubernetes v1.35.1, containerd 2.2.1, Calico CNI 1.0 and Istio
1.30.2. All three workload bindings were qualified, with current grants and three
ready containers per Pod. Inspection of the actual proxy configuration found 68
governed HTTP Connection Managers with informational forwarding disabled.

The campaign applied explicit runtime values through the public operator chart:
`A2A_RESPONSE_ENABLED=true`, boundary publication and the local OTLP endpoint.
Its demo-owned Istiod used `ENABLE_100_CONTINUE_HEADERS=false`. Sample-owned CE
JSON allowed the reverse worker-to-coordinator edge and applied a response content
rule to that destination. These campaign overrides do not change the native
launcher's default `BOUNDARY_ACTIVITY_ENABLED=false` settings. The private harness
and exact deployed image/Pod/binding evidence are retained with the local report.

| Case | HTTP | Worker / MCP executions | Result |
|---|---|---|---|
| Normal message | 200 | 1 / 1 | Requests and responses allowed at both physical hops |
| Credential-bearing request | 403 | 0 / 0 | Blocked before worker execution |
| Response-only content rule | 403 | 1 / 1 | Worker response blocked; marker absent from caller result |
| Normal message after block | 200 | 1 / 1 | Requests and responses allowed again |

The sender and receiver proxies produce separate audits. Each response used a
fresh span, reversed the canonical pair and linked its own request audit ID. When
the worker-side proxy blocked the response, the coordinator-side proxy evaluated
the resulting denial response before delivery. Actual Pod UIDs and application
instances stayed stable within every case. A preliminary call before admission
finished failed closed locally; it is not a passing policy case. A first verifier
assumed one physical hop and was corrected to require both rather than discard
the additional records.

CFN and Demo CE code, contracts and image contents were unchanged. Their immutable
registry digests matched the preceding NOA campaign:
`cfn@sha256:0dcd0bd90a6ddd957406c019de5fdf5cba54cbe4de3a252b57dd99cf1b5cd19c`
and
`demo-ce@sha256:2fa403cc069dbad0c262dafc4cbce2e8f54184a95b5f86b7943f2b1794a09e3d`.
The filter was `ioc-enforcement-sidecar:response-dev`, the proxy runtime was
`ioc-enforcement-envoy-runtime:dev`, and the native operator/guard used the
previously qualified `ioc-noa-response-review-operator:fix` and
`ioc-noa-response-review-node-guard:fix` artifacts.

Final local evidence is
`integration-results/sample-response-20261127/gates-minikube-064d5c75e0ba422a8458bab041b7ecf2.json`,
with immutable images, Pod UIDs, effective response flags, binding status and
`native-safe-hcm.json` beside it. The profile was stopped with its data retained
before restoring the Compose campaign. This is live qualification of the declared
Sample paths with these explicit inputs, not general containment or production
acceptance. The separate controlled-CF raw-socket barrier campaign is documented
in the [Compose validation](../../docker-compose/example-mas/validation.md#envoy-request-and-json-response-gates--2026-11-27).
## OSS readiness integration campaign - 2026-11-30

The combined local branch `integration/oss-readiness-qualification` at `e93739dd`
includes the 13 independent review fixes and main `bd6b8dd2`. The fixes are draft
PRs #407-412 and #414-420; this campaign does not imply they are merged.

A fresh profile, `ioc-example-mas-oss-20261130`, used Kubernetes v1.35.1,
containerd 2.3.4, Calico, pinned Agent Sandbox/OpenShell components and native ARM64
images built from that tree. The profile has 8 CPUs and 10GiB RAM. Real CFN,
management, demo CE, SCOPE API, event exporter, normalization and databases ran
locally with the current SCOPE deployment. No LLM or simulated CF was used.

| Check | Observed result |
|---|---|
| Fresh bootstrap and physical admission | Three sandboxes admitted; original application Deployments stopped; empirical CNI deny/exact-allow checks passed |
| A2A and MCP allow | HTTP 200; worker and MCP counters each increased exactly once; two committed authorizations and two linked HTTP 200, normally completed responses |
| A2A CF block | HTTP 403 with explicit CF BLOCK, not failure posture; both counters unchanged; committed authorization |
| Controlled CFN outage | CFN scaled to zero; HTTP 403 with classified fail-closed authorization; unchanged counters and sandbox binding; CFN restored in cleanup |
| Recovery | Fresh allow/block checks passed after CFN restart with the same application instances |
| Independent SCOPE readback | All six normal/recovery authorization references matched raw SDK spans and normalized events; MCP tool activity is a child of its separately identified `mcp.message.sent` transport span |

The normal and recovery evidence directories under `integration-results/` are
`example-mas-minikube-82d9a208616147e682859018ef39cd8b` and
`example-mas-minikube-104286ece4af4e21a152919dbc56db86`.
`oss-readiness-20261127/` holds the outage, activity readback and build/test logs;
the directory retains the campaign's original start date. Generated credentials,
canonical IDs and runtime evidence remain ignored, not committed.

The same combined tree passed `make build`, full Go race tests, 871 repository
Python tests (four skips), 90 CLI tests, Docs/Beads checks, native ARM64 SHADi Rust
workspace tests/Clippy, and the standalone MCP crate's tests/Clippy/build. The
actual Envoy Go ABI/mTLS test and real Istio Go/Wasm positive, negative-control
and local-workload regressions passed separately using protocol fixtures. They
do not claim live Kubernetes Envoy or SHADi application qualification in this run.

An initial Rust build exceeded its 4GiB limit; the single-job 8GiB rerun passed.
An initial image-staging attempt found incomplete local CF image content;
re-pulling those configured images repaired the cache without deleting data.
Earlier interrupted Go timing checks were rerun successfully. Neither failure
was treated as a passing result or bypassed with a weakened assertion.

This is developer qualification of the declared A2A/MCP paths, not production
acceptance, a multi-node upgrade/rollback campaign, an LLM/provider test, or a
proof of universal non-bypassability. Broader OSS hardening remains separately
tracked in Beads.
