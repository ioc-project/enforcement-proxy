<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Docker Compose validation

**Deployment migration note — 2026-11-26:** dated OXP runs below preserve the
versions and worker topology exercised at the time. The CF #139/SCOPE defaults
now use `ioc-analytics-api`, normalization only and the event exporter. Retired
worker/MCE observations are historical, not current startup requirements. See the
[current deployment contract](../../../docs/dependencies.md#scope-cognition-fabric-integration);
these earlier runs do not qualify live behavior after this migration.

Live campaign: 2026-11-16, against main `2354b7d` plus the example-guide integration
fixes in this PR. The full managed CFN/OXP platform, published demo CE, two agents
and real MCP server ran on Docker Desktop ARM64. Application and proxy artifacts
were built from this checkout with `images=local`; published product defaults
remain `latest`. Native OpenShell uses pinned upstream v0.1.6 manifests.

This campaign replaces the earlier 2026-11-10 qualification limits: full OpenShell
committed-audit verification now passes. These are local developer observations,
not production or release acceptance.

## Live acceptance

The same canonical MAS, agent/MCP IDs and exact Compose workload references were
retained across every adapter. Automatic onboarding used its protected receipt;
external onboarding used the ignored `identities.test.yaml`. Each ALLOW executed
worker and MCP once. Each BLOCK left both counters unchanged, with stable actual
application instances within each case. Committed CFN records matched the exact
MAS, trace and canonical source/destination IDs.

| Adapter | Bootstrap | External YAML | Evidence directories under `integration-results/` |
|---|---|---|---|
| Envoy | PASS | PASS | `example-mas-c7a4e50d627a43b186475a076ea6adae`, `example-mas-458270f1dc584f0099a2730c6eab0c77` |
| OpenShell, native v0.1.6 | PASS | PASS | `example-mas-68f4cd61c380400f9af9c52a66696683`, `example-mas-e9c9264a0b574b32b3804e60970730d3` |

Every directory contains `evidence.json` and independent exact-trace
`oxp-sdk-events.json` readback from ClickHouse. Genuine Observe SDK
`a2a.message.sent` events reached OXP for both cases; allowed workflows also
contained `tool.started` events.

OpenShell additionally qualified actual native sandbox/container identities,
nonroot/network isolation, current leases, committed middleware authorization
variants and linked response observations on both allowed edges. The allowed
workflow produced four committed rows; BLOCK produced one. Full `verify` records
`audit_qualified=true` only after those checks. Standalone `smoke` remains a
separate check and does not claim persisted audit coverage.

The campaign exercised public adapter transitions. Adapter transitions retire
the previous execution generation before activating the next;
they do not promise zero downtime. CF's published amd64 images and locally built
ARM64 adapter components retained their own explicit architecture selections.

## Recovery and retained state

An invalid external YAML suspended Envoy. A neutral request returned HTTP403 and
left worker/MCP execution counters and instance IDs unchanged. Restoring the exact
input recovered automatically, followed by fresh ALLOW/BLOCK and CFN readback.
The local watcher record is `example-mas-docker-live-watcher-20261116.json`; the
recovered run is `example-mas-01e8cda466324dbc89bfe89773f54fac`.

Removing native OpenShell identities retired all three actual workload containers,
kept original Compose services stopped and closed the ingress. Restoring the same
file admitted new native instances automatically; a fresh ALLOW/BLOCK run passed
committed middleware audit readback. The retirement record is
`example-mas-docker-native-retirement-watcher-20261116.json`; the recovered run is
`example-mas-426527be3b044596b3edb87dfaf87cd9`.

Restarting the controller retained its Docker state volume and passed fresh CFN
verification (`example-mas-97a73ecff40048de94051c19ee318916`). The final `down/up`
cycle retained that same state volume and the exact running CFN/OXP datastore/API
containers and named volumes. The recovered run
`example-mas-f9cfa5550aa74c2297d191e6c9895cd1` passed ALLOW/BLOCK, destination effects,
CFN readback and SDK telemetry. The storage snapshot is
`example-mas-docker-storage-recovery-20261116.json`.
The stack is left running in Envoy mode with the external YAML selected.

The separate [Minikube campaign](../../mini-kube/example-mas/validation.md) records
native Kubernetes qualification of this same application. Docker and Minikube own
their application, setup and private inputs independently.

## Checks and scope

The container application suite passed 28 tests using the real Observe SDK and
real local HTTP/MCP transports. Repository `make test` passed all Go packages and
798 Python tests, with four explicitly skipped tests. Build, lint, pre-commit,
Compose rendering and documentation consistency are separate from live evidence.

The application needs no external model/provider credentials. Provider-dependent
analysis and LLM traffic are outside this campaign. Declared mediated paths do not
establish universal containment or arbitrary-protocol coverage. Audit delivery is
bounded and asynchronous; the observed committed records do not remove its loss
semantics.

The protected `.env`, canonical test YAML, provisioning receipts, native trust,
generated state and all live evidence remain ignored. Existing NOA profiles,
containers and data volumes were preserved. No data volume or CFN record was
deleted for this campaign.

## Reproduce

Configure [the guide](README.md), then run the same identity file with each adapter:

```sh
make demo name=example-mas infra=docker adapter=envoy bootstrap=yes action=up
make demo name=example-mas infra=docker action=verify
make demo name=example-mas infra=docker adapter=openshell bootstrap=no action=attach \
  identity="$(pwd)/demos/docker-compose/example-mas/identities.test.yaml"
make demo name=example-mas infra=docker action=verify
```

Use `images=local` for current-checkout product builds; public CF modules need no
build token. `build=false` reuses the application image.
## Envoy request and JSON response gates — 2026-11-27

The November run used the historical ADR 0052 profile. The [response qualification record](../../../docs/validation/noa-sdk-agent-output.md#historical-campaigns) identifies the artifact and scope.

## Isolated Envoy qualification — 2026-12-14 (#453)

The generic example MAS passed real CF/SCOPE/Demo CE qualification without an
external application or model provider. This qualifies the example's declared
coordinator → worker A2A and worker → MCP HTTP request paths. On 2026-12-14 the user narrowed #453 to this generic example qualification.
External-MAS qualification is separately deferred in Beads `ioc-scaling-enforcement-proxy-n0km`;
the separate MCP stdio issue #452 remains on hold.

### Environment and versions

A dedicated Docker-in-Docker engine (`d3507f48-1ba5-47fe-a298-87ffc01dee8a`)
ran inside `ioc-example-live-453-20261214`, limited to 4 CPUs/5 GiB. It has no
published host ports, no host Docker socket mount, and listens only on its own
Unix socket. All deployment, verification and outage commands ran inside it.
Before/after inspection confirmed all 23 pre-existing outer containers retained
their IDs, running state, start timestamps and restart counts.

The example and CLI used proxy base `2d14388b4cc948165d05b1d19fc7d63961d58fcf`
plus the local qualification changes. CF deployment manifests came from
`806c80e667884e4c61ca1b6dff5114e6b9757b69`. Published proxy/CF images were reused;
this is not a claim that those binaries were built from these checkout revisions.
The evidence bundle records each actual image ID, digest, platform and available
source revision in `runtime-images.json`, containers in `runtime-containers.json`,
and the local source patch/hash in `qualification-source.patch`/`revisions.json`.

Pinned CF image digests used in the successful run (linux/amd64):

| Image under `ghcr.io/ioc-project/` | SHA256 |
|---|---|
| `ioc-scale-cf-mgmt-svc` | `0165292e1c4bb9fcc7cde540ba1019a06f7b885eb4b5786f618c6e63e5102e4c` |
| `ioc-scale-cfn-svc` | `30b9bccf493e492fcbf692a09fbadcade54ec33783e17b6549e0bd3b60ad9132` |
| `ioc-scale-cf-demo-ce/demo-ce` | `e1603a70b740e5cb5e713f3f37e9e6e8b6b5e08e5a889a853e2c702eabb8d6b3` |

The freshly built ARM64 example image is
`ioc-example-mas@sha256:7b03d59098809b45a3304cbee6b714eff6aa2d000646d04112791ccc6a57872d`.
SCOPE API, normalization worker and event exporter explicitly used ARM64.
The deployment's normalization worker hardcodes `host.docker.internal:8081`;
inside this nested engine its hosts entry was set to the isolated Compose gateway
`172.19.0.1`, keeping its traffic on this campaign's SCOPE API. Reapply this mapping
if recreating that worker, or supply an equivalent deployment override. No shared
CF checkout or pre-existing container was changed.

### Observed results

Successful evidence: `integration-results/example-mas-9a4f7338508549dc82ca9af948dc79ef/evidence.json`.
Supporting bundle: `integration-results/example-453-20261214/` (ignored local artifacts).

| Case | HTTP | Worker/MCP count deltas | Committed proxy audit rows |
|---|---|---|---|
| Allow | 200 | +1 / +1 | 2, A2A and MCP ALLOW |
| Deny sensitive input | 403 | 0 / 0 | 1, A2A BLOCK |
| CFN stopped, fail closed | 403 | 0 / 0 | 1, DEGRADED, upstream not called |
| CFN restored, fresh allowed request | 200 | +1 / +1 | 2, A2A and MCP ALLOW |

Worker and MCP instance IDs remained stable within each case. The outage stopped
only the exact owned CFN container after checking engine ID and Compose ownership;
the same CFN was restored and became healthy before audit readback. No CE
evaluation occurred for the outage trace. A fresh recovery request passed.

Independent ClickHouse readback retained 60 SDK events in `scope-sdk-events.json`.
For allow, deny and recovery, the A2A audit's event ID, trace ID and span ID matched
those events. Correlated CE logs show `evidence.selected` from `oxp_realtime` with
confirmed trace identity before `evaluation.complete`; `predecision-checks.json`
records those checks and timestamps. This establishes pre-decision A2A input use,
not merely eventual telemetry delivery. MCP decisions were identity-only with
`CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC`; this run does not qualify MCP content-policy
inspection or complete causal history. Response gating, OpenShell, model calls,
web/search, process-internal calls and universal containment were not exercised.

### Corrections and reproduction

Failed attempts are retained. Platform mismatches were corrected by selecting
explicit architectures. The initial November management image with the current
CFN returned `POLICY_CONTEXT_INVALID` before CE invocation: a fail-closed response
was correctly rejected as an allow-test failure. Updating only the isolated
management service to the pinned digest above resolved it. A subsequent attempt
while the controller was replacing application containers failed its counter
read; the successful run started after the applications stabilized.

Use the guide's managed Envoy setup with the pinned compatible images and an
isolated daemon. Set `EXAMPLE_VERIFY_CF_FAILURE=true`,
`EXAMPLE_VERIFY_ENGINE_ID` to that daemon's actual `docker info` ID,
`ENFORCEMENT_FAILURE_POSTURE=fail_closed`, `CE_CONTEXT_WAIT=12s`,
`CF_ENFORCEMENT_TIMEOUT=15s` and `DEMO_CE_LOG_FORMAT=json` in the protected owner
file. Run `run.py verify --adapter envoy` from inside that environment with
`EXAMPLE_ENV_FILE` selecting its owner file. The verifier now covers the outage
and recovery as well as allow/deny, restores CFN in `finally`, and requires exact
single destination execution for allowed requests. Never point this outage
campaign at a shared stack. The capture script and hashed evidence manifest are
retained alongside the local supporting bundle; private owner inputs remain ignored.

After evidence capture, the dedicated outer runner was stopped to release
resources. Its Docker data volume and local evidence were retained. Restarting
that runner is a new execution session; do not present retained evidence as a
fresh qualification.

Validation after these changes: `make build` passed; `make test` passed all Go
packages and 984 Python tests in 658.380 seconds (5 explicit skips).
`make docs-beads-check` and `git diff --check` passed. These regression results
are separate from the live evidence above. No commit or push was performed.

## Released CLI 0.3.0 live qualification — 2026-12-14

A fresh real CF/SCOPE/Demo CE campaign passed using the released PyPI CLI 0.3.0
and the generic example MAS, with Envoy, coordinator → worker A2A and worker →
MCP HTTP. No external MAS integration was used. This campaign exercised the new
pre-campaign `qualification snapshot`, evidence `record` and local `status` workflow.

The dedicated runner `ioc-cli030-live-20261214` used a fresh Docker engine
`918c7bcf-b87a-4ed2-a06e-fa9e66724f78` and volume, limited to 4 CPUs/5 GiB,
with no published host ports or host Docker socket mount. All 33 pre-existing
outer containers (24 running) retained their IDs, states, start/finish timestamps,
restart counts and image IDs after the campaign and cleanup. The earlier #453
runner was untouched. Only this campaign's runner was stopped after capture;
its volume `ioc-cli030-live-20261214-data` and local inputs/evidence were retained.

Source was `b54e29fa6da68b86a077ae154088a0a8a3191355`; CF manifests remained at
`806c80e667884e4c61ca1b6dff5114e6b9757b69`. A campaign-only Compose override
set the normalization worker's `API_BASE_URL` to `http://ioc-analytics-api:8000`,
keeping it within the isolated network. Its patch SHA256 is
`a6233979de7a73d43125edc832b13d3c7d8176b814dac68a304f20f9932ead8c`.
The shared CF checkout was unchanged. The application was freshly built as
`sha256:13fcca15bc281d72110d01b16dab9367e1b1f7134656139aa2ae58f670adb325`.
Published proxy/CF images were reused; `runtime-images.json` records all actual
image IDs, platforms, digests and available revisions, independently of source HEAD.

### Campaign evidence and results

The retained local bundle is `integration-results/cli030-live-20261214/`.
Campaign ID: `cli030-live-20261214-envoy`.
Pre-traffic snapshot ID: `6aa631d22c17424db13f8f7741b5d0cf`.
The report completed at `2026-12-14T13:21:59.923636+00:00`.

| Case | HTTP | Worker/MCP count deltas | Committed proxy audit rows |
|---|---|---|---|
| Allow | 200 | +1 / +1 | 2 |
| Deny sensitive input | 403 | 0 / 0 | 1 |
| Owned CFN stopped, fail closed | 403 | 0 / 0 | 1, upstream not called |
| Same CFN restored, fresh request | 200 | +1 / +1 | 2 |

Instance identities remained stable within each case. Independent ClickHouse
readback captured 60 SDK events; correlated CE logs establish A2A evidence
selection before decision for allow, deny and recovery. The outage trace had no
CE invocation, and the same owned CFN was restored healthy. MCP decisions were
identity-only; this does not qualify MCP content inspection. Response gates,
OpenShell, model/web/search calls, in-process calls and universal containment
remain outside this campaign's scope.

`campaign-report.json` records all six checks as passed: allow, deny, CF failure,
recovery, audit and pre-decision evidence. `evidence.json`, `execution-checks.json`,
`predecision-checks.json`, trace logs, SDK events and runtime inventories support
those results. `snapshot.json`, `qualification-receipt.json` and
`sha256-manifest.json` retain the association and artifact hashes. Protected owner
inputs and full machine evidence stay in ignored local storage.

Both the runner's released CLI and the host-installed CLI 0.3.0 returned
`status: matching`, `result: passed`, with no changed inputs. The host repeated
this check after the runner stopped, with Docker access deliberately unavailable:

```sh
DOCKER_HOST=unix:///private/tmp/cli030-status-no-daemon.sock ioc-proxy-cli \
  --config integration-results/cli030-live-20261214/source/demos/docker-compose/example-mas/.local/ioc-proxy-cli/setup.json \
  --json qualification status
```

`status-local-final.json` retains that final result. `runtime_checked: false`
correctly describes this local evidence lookup: it does not assert that a runtime
is currently running. `compatibility` separately retains static
`needs-verification` and exposes `live_qualification: matching` with result
`passed`. Keep the retained inputs and artifacts intact to reproduce the match;
a later execution requires a new campaign and snapshot.

This validation ran the live verifier and the released snapshot/record/status
commands; it did not rerun the source build/unit suite. No implementation files
were changed. Documentation/Beads consistency and whitespace checks passed.
