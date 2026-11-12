# Docker validation

Observed on 2026-11-10, using the proxy main base `48ed3874` plus the local
example-MAS changes in this worktree. This is local Docker evidence, not release
or production acceptance. Kubernetes validation is deferred.

Alignment on 2026-11-12: current main includes the CFN middleware audit contract
and delivery support. The results below describe the 2026-11-10 run against the
previous contract; they have not been rerun against the aligned runtime. The
example's native smoke still does not qualify committed OpenShell audit readback.

The complete managed CFN/OXP platform, published demo CE, two Python agents and
real MCP server ran on Docker Desktop ARM64. The same canonical MAS and resource
IDs were retained when switching adapters or choosing automatic/external inputs.

| Adapter | Automatic bootstrap | External identity YAML | Committed CFN audit readback |
|---|---|---|---|
| Envoy | PASS | PASS | PASS for both A2A and MCP edges |
| SHADi, native SLIM/IPC | PASS | PASS | PASS for both A2A and MCP edges |
| OpenShell, native v0.1.6 | PASS native enforcement smoke | PASS native enforcement smoke | Blocked by the pinned CFN audit contract (`hck.2`) |

Envoy/SHADi `action=verify` checked fresh ALLOW/BLOCK traces, exact canonical IDs,
independent worker/MCP execution counters and committed CFN records. OpenShell
`action=smoke` checked actual Ready sandboxes, identity bindings, active leases,
nonroot/network isolation, real CF disposition RPC results and destination effects.
It explicitly records `audit_qualified=false`; it cannot establish persisted
OpenShell audit delivery. An HTTP refusal alone does not pass either verifier.

Independent SELECT-only ClickHouse queries confirmed genuine Observe SDK spans,
SDK runtime events and normalized A2A/MCP events for the exact four OpenShell
smoke traces. Each ALLOW trace included the coordinator, worker and MCP identities;
BLOCK traces included the coordinator only. Earlier Envoy/SHADi flows also reached
OXP. No application-local policy engine or replacement SDK was used.

## Lifecycle checks

Live Envoy checks passed for both external and automatic identity sources:

- An invalid external YAML suspended the installation; the request received HTTP
  403. Restoring the exact original file requalified the workloads.
- A valid-shaped agent-ID change in automatic output was rejected because it
  differed from the provisioning receipt. Restoring the original bytes recovered
  the installation; the canonical CFN IDs were retained.
- Restarting the native controller recovered to `Active` using the same persistent
  Docker state volume. Both cases then passed fresh ALLOW/BLOCK and committed
  CFN audit readback again.

The final `down` retired the application while preserving the same CFN/OXP/CE
containers and named data volumes. `up bootstrap=no` then recovered with the same
external YAML, returned to `Active` and passed fresh committed-audit verification.
The demo is left running in Envoy mode with `identities.test.yaml` selected.

## Reproduce

Configure the protected `.env` as described in [the guide](README.md). Retain the
same IDs while changing adapters. Run `action=up bootstrap=yes` for automatic
onboarding, or `action=attach bootstrap=no identity=/absolute/identities.test.yaml`
for developer-managed IDs. Then run `action=verify` for Envoy/SHADi, or
`action=smoke` for OpenShell. Application images must use the Docker engine's
native architecture for OpenShell.

Run `action=runtime-test` for application/SDK tests. The final local application
test image passed 28 tests; 117 example setup/verifier tests passed independently.
`make build`, the three Docker `action=doctor` profiles, shell syntax checks,
SPDX checks and `make docs-beads-check` also passed. Unit tests and static renders
are separate evidence from the live results above.

## Local evidence

Ignored artifacts from this run are under `integration-results/`:

- `example-mas-docker-matrix-3fc634c2dbf644ba9ec0a54c5ea377a3/summary.json`
  links all four Envoy/SHADi runs and their CFN audit evidence.
- `example-mas-openshell-smoke-f17cb820420f4deea7e58623d0618d8f/evidence.json`
  captures automatic-bootstrap OpenShell.
- `example-mas-openshell-smoke-64734905d99645208f1d3115fd97d30f/evidence.json`
  captures OpenShell with the external YAML.
- `example-mas-sdk-telemetry-33ac50c3e247428eb36901072347a845/evidence.json`
  captures exact-trace SDK and normalized-event readback.
- `example-mas-docker-final-53420eb9c95645dc95612c2f2c14b72e/summary.json`
  records all eight successful watcher, receipt and controller recovery stages.
- `example-mas-down-recovery-81630a7d6a604fb1a30fccfbd5418aa9/evidence.json`
  records preserved platform containers/volumes and successful down/up recovery.

The owner `.env`, canonical test YAML, bootstrap receipt, generated adapter state
and evidence stay ignored. No volumes or CFN records were deleted for validation.

The consolidated local summary, including observed container/image IDs, is
`example-mas-docker-validation-final-c132932156fb4b95bcd2c3089706f126/summary.json` under `integration-results/`.
