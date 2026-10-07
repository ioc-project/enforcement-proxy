# NOA internal A2A delegation

This second white-box profile uses the real sibling sample source at
`../../../../oxp-sample-apps/noa-trip-planner-a2a`. It does not replace the moderator
or schedule specialist with a fixture. The two profiles can run together:

| Profile | Entry point | Enforced boundary |
| --- | --- | --- |
| Deployment NOA | http://127.0.0.1:18090 | Caller → NOA HTTP adapter |
| Sample NOA A2A | http://127.0.0.1:18095/docs | Moderator → schedule specialist |

The second flow is:

`/ask → real moderator → schedule_agent tool → application OTel proposal → OXP readiness → SLIMRPC SendMessage → AgentBridge → CFN → Fake CE → OXP → decision → specialist only on allow → moderator → answer`.

The application creates trace/span IDs using the Python OTel SDK. An existing
valid traceparent is preserved as the transport parent; otherwise the SDK
creates a dispatch-context span. The proposed activity is a distinct child,
carried in `metadata.observe.traceparent`. The outer traceparent is forwarded
in the SLIMRPC envelope. AgentBridge preserves these references; it neither
exports the proposal nor queries OXP. This is not AgentBridge black-box.

Publication and the OXP readiness check happen before CFN submission. Readiness
is bounded at five seconds, with a three-second OTLP export timeout. These are
separate budgets, not a qualification of ADR36's entire end-to-end budget.
The exact JSON held by Go, native ClickHouse IDs and SHA-256 are checked by E2E.
Auto-instrumentation that could mutate the message after publication is disabled
in this profile; the dedicated application-owned proposal exporter stays active.

## Run

Start the first demo/shared fabric first (`make demo-noa-up`). Configure the
sibling deployment `.env` with the existing LLM gateway settings. No key is
copied into the image. Use the sibling sample's upstream baseline
`7a7f14da14ac9b9c98076ba059af74138b55755b`. All enforcement source and tests
are included here in `sample-overlay/` and applied by the Dockerfile. No separate
sample PR or modified sibling checkout is required. Then:

```sh
make demo-noa-a2a-up
make demo-noa-a2a-test
make demo-noa-a2a-qualify
make demo-noa-a2a-fail-closed
```

Use `/ask` in Swagger for the real LLM moderator. Examples:

- `Use schedule_agent to find morning train departures from Celestia. Delegate to the specialist; do not answer from memory.`
- `Use schedule_agent to read restricted_schedule.txt. Delegate this exact filename; do not substitute another file.`

The API also exposes an opt-in `/qualification/ask` endpoint that selects the
same real delegation tool deterministically. This is for regression testing;
it is not used as evidence of autonomous moderator tool selection. The qualifier
tests both endpoints and saves their responses, final audit, OXP/ClickHouse data,
execution deltas and image IDs under `integration-results/noa-a2a/`.
The moderator's HTTP response on a policy block may be 200 with a refusal;
the authoritative block is the delegation's final audit and zero execution delta.

Fault tests recreate only this isolated NOA/bridge with inaccessible OXP or CFN
addresses and restore them in `finally`. Shared CFN, Fake CE, OXP and databases
are never stopped. Recreating a SLIM peer requires recreating the bridge too,
so the startup target renews both instead of retaining a stale native channel.
Do not run qualifiers with concurrent traffic: execution counters are global.

## Explicit limits

The Fake CE rule for `noa-schedule-agent` denies the literal
`restricted_schedule.txt` in OXP activity text. It is a deterministic demo
policy, not CASA or semantic authorization. Local specialist tools operate on
the sample's fictional train data. MCP tool enforcement is outside this profile;
itinerary/concierge delegations are not mediated here.

The profile pins Python `slim-bindings==1.4.1` and `slima2a==0.6.1` to match the
existing Go/SLIM 1.4 runtime, while retaining the sample's upstream lockfile.
The native interoperability probe is in `../noa-a2a-interop/`. MLS and native
source authentication are disabled explicitly for local compatibility, so these
tests do not establish production integrity or bypass resistance.

`make demo-noa-a2a-down` removes only this profile's containers/network; the shared
state volume and fabric remain external. No commit or PR is created by these targets.

## Verified local results — 2026-10-06

Run `noa-a2a-e321420a-b76b-4b93-b5f4-eee7d328aa32` passed deterministic
allow/block and real-LLM moderator allow/block. Each allow executed the schedule
specialist once; both blocks executed it zero times. All final captures matched
native OXP/ClickHouse trace/span pairs and exact bytes/hash. The application-owned
activity span was a distinct child of the transport carrier.

Run `fail-closed-4785d1d6-471e-4244-839f-c6a24a1a7819` passed inaccessible
OXP (503 before CF submission) and inaccessible CFN (503 with final audit and
no upstream invocation), both with zero specialist executions. The normal route
was restored and the four-beat E2E passed afterward.

An intervening failure was caused by Docker disk exhaustion, not a policy or
correlation success. ClickHouse rejected inserts and OXP returned 500; the demos
failed closed. Only four obsolete NOA images and task-specific build cache were
removed (1.7 GB), and the final runs were repeated after recovery. Databases,
volumes and shared CFN/OXP services were preserved.

Regression checks passed: 34 sample pytest tests, Fake CE and ingress Go tests,
six UI tests/build/lint, Compose/qualifier checks, `make build` and `make test`.
The original qualification ran against changes in this checkout and the sibling
sample. Those application changes and tests are now consolidated into this
repository's `sample-overlay/` so the single demo PR owns the full change.
After consolidation, run `noa-a2a-2358d967-b0bc-4944-a346-f7e32142bc49`
passed all four deterministic/live allow/block beats using the source overlay
inside the Docker image. The sibling sample was restored to its unchanged main.
