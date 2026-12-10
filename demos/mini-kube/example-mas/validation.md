<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Example MAS Minikube validation

**Envoy response authorization, 2026-12-10.** On Kubernetes 1.35.1, the opt-in
verification returned HTTP 200 for an allowed request and HTTP 403 for a blocked
request with no worker or MCP execution. When the CE blocked the SDK output,
the worker and MCP each executed once, both mesh proxies recorded the blocked
response, and the caller received HTTP 403. A fresh allowed request returned
HTTP 200. The response gate defaults to disabled. [Configuration and commands](README.md).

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
| OpenShell | PASS | PASS | `example-mas-minikube-37d3b9cc5dc8477187a561ea76668fa6`, `example-mas-minikube-5826d1e3c3d74079b78ffe8f8d66c5a3` |

OpenShell acceptance additionally required current native leases, exact physical
sandbox/Pod identities, stopped source Deployments, nonroot/capability/volume
checks, committed middleware authorization variants and linked response observations.
The two allowed edges produced four committed rows; the blocked A2A request
produced one. Envoy used controller-generated Istio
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
revisions remain required during activation. The campaign's adapter transitions
drained prior execution before admitting the target adapter. Completed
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

## Envoy request and JSON response gates — 2026-11-27

The November run used the historical ADR 0052 profile. The [response qualification record](../../../docs/validation/noa-sdk-agent-output.md#historical-campaigns) identifies the artifact and scope.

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
Python tests (four skips), 90 CLI tests and Docs/Beads checks. The
actual Envoy Go ABI/mTLS test and real Istio Go/Wasm positive, negative-control
and local-workload regressions passed separately using protocol fixtures. They
do not claim live Kubernetes Envoy application qualification in this run.

An initial image-staging attempt found incomplete local CF image content;
re-pulling those configured images repaired the cache without deleting data.
Earlier interrupted Go timing checks were rerun successfully. Neither failure
was treated as a passing result or bypassed with a weakened assertion.

This is developer qualification of the declared A2A/MCP paths, not production
acceptance, a multi-node upgrade/rollback campaign, an LLM/provider test, or a
proof of universal non-bypassability. Broader OSS hardening remains separately
tracked in Beads.
