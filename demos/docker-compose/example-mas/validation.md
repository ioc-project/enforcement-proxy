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
| SHADi, native SLIM/IPC | PASS | PASS | `example-mas-1ff2c81521ee48fd83151a9c38b8e0af`, `example-mas-b17e0ad7553945188c75f18fa8d63a1c` |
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

The campaign switched Envoy → SHADi → OpenShell using the public launcher. Adapter
transitions retire the previous execution generation before activating the next;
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
make demo name=example-mas infra=docker adapter=shadi bootstrap=no action=attach \
  identity="$(pwd)/demos/docker-compose/example-mas/identities.test.yaml"
make demo name=example-mas infra=docker action=verify
make demo name=example-mas infra=docker adapter=openshell bootstrap=no action=attach \
  identity="$(pwd)/demos/docker-compose/example-mas/identities.test.yaml"
make demo name=example-mas infra=docker action=verify
```

Use `images=local` for current-checkout product builds; public CF modules need no
build token. `build=false` reuses the application image.

## SHADi authorization audit regression — 2026-11-18

The `rgv5` correction was built into `ioc-rgv5-verifier:20261118`
(image ID `sha256:84ca9b7c41fdf9cb41dd15e95ee8276830b263aceeee897473dca370368019a2`)
from main `030e811` plus the two-line handler correction. The normal SHADi
Example MAS run `example-mas-efc1960f097546a98a0884d74b0d0367` passed real CF
ALLOW/BLOCK, independent worker/MCP counters and committed CFN audit readback.
Earlier startup attempts failed while services were recovering, including an
OXP Cognition Store connection initialization timeout; they are not passes.

The opt-in `TestLiveActivationRetirementAfterCFAllow` then reused an actual
published ALLOW activity. It used the real CF client, handler, file activation
gate, delivery worker and append client. After CF returned ALLOW, the harness
revoked its isolated file lease before returning control to the handler. The
handler returned HTTP 503/deny with no activation proof, preserved ALLOW and
`activation_expired_or_replaced`, and left application/upstream fields unspecified.
The committed receipt `12b0bf3e-9bcf-4b39-bb22-4b3db17425dd` was independently
read back through the CFN audit HTTP API and compared with the emitted record.

Ignored evidence is under `integration-results/rgv5-live-20261118/`, including
`docker-test.log`, `docker-readback.json` and `provenance.json`. The fault harness
uses authenticated-host test input and controlled lease revocation; it does not
exercise a real sender racing controller retirement over SLIM/mTLS. The normal
MAS run separately qualifies that transport without the injected retirement.
This is local developer qualification, not production or release acceptance.
