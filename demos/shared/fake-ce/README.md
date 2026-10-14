# Shared Fake CE

One directory, Dockerfile and executable for NOA and Financial Assistant. The
published CF Go module owns the gRPC contract, including `span_id`. Lifecycle
registration, conflict recovery via PATCH and heartbeat share one HTTP client.
The registration/store patterns were inspected in
[ioc-scale-cf-demo-ce](https://github.com/cisco-eti/ioc-scale-cf-demo-ce/tree/cf57fac56dc20c3cce8047fea46b7562a1f62d46);
its Python implementation and stale local protobuf are not copied.

## Profiles

| `CE_PROFILE` | Consumer | Decision evidence |
|---|---|---|
| `reference-policy` | NOA Envoy | Configured MAS and literal source/destination rules; native callbacks retained; scoped findings read/written through OXP |
| `published-content` | Financial | Exact demo-owned proposed activity from OXP and deterministic content rules |
| `trace-fixture` | Restored NOA SHADi qualification | Explicit controlled trace-arm fixture |

An omitted profile retains existing fixture callers' selection by `OXP_API_URL`.
Unknown explicit profiles fail startup. Only the profile selected at startup runs.
The obsolete native NOA parent-span resolver and duplicate callback implementation
were removed.

## Configuration

`OXP_API_URL` is the sole OXP address. In `reference-policy` it accesses Cognition
Store; in `published-content` it resolves the demo-published activity. The controlled
`trace-fixture` profile leaves it empty. There are no `POC_` environment variables.

Common lifecycle settings: `CFN_URL`, `ADVERTISED_GRPC_ADDRESS`,
`GRPC_LISTEN_ADDRESS`, `CE_NAME`, `CE_VERSION`, `CE_PROFILE`, `CE_POLICY_FILE`.
Reference policy also requires `CE_MAS_FILE` and accepts `CE_EVENT_SERVICE` and
`HTTP_LISTEN_ADDRESS`. Heartbeat runs once per second. HTTP and gRPC default to
18000 and 18001. The services use the existing trusted local demo network.

Reference rules require unique IDs, ALLOW/DENY effects, a reason and at least one
literal source/destination selector. DENY overrides ALLOW; unmatched routes are
denied. Full MAS context is not claimed: responses report `DEGRADED_ATOMIC`.
Findings are read by MAS/trace and by session only if CF supplies it; a native
session ID is never inferred from trace ID. Store failures fail the RPC. Foreign
MAS requests are denied without accessing their Store scope. Caller cancellation
is preserved and reference-policy evaluation has a 1.5-second ceiling.

Native callbacks at `POST /events` validate
service scope, time and optional trace/span pair. The deduplicated inbox is capped
at 4096 events and 15 minutes, with no persistence or replay claim.
`GET /events?trace_id=...&span_id=...` returns exact matches. Events do not yet
supply the held message's content for authorization. Reference-profile health,
registration readiness and metadata are available at `/healthz`, `/readyz`, `/info`.
Published/trace profiles retain `/health`, `/registration` and their controlled
fixture endpoint for the existing Financial/SHADi drivers.

## Build and qualification

From `demos/shared`:

```sh
go test -race ./...
docker build --secret id=github_token,env=GITHUB_TOKEN -f fake-ce/Dockerfile -t ioc-scale-cf-deployment-demo-fake-ce .
```

The NOA Envoy overlay selects reference policy directly; no second CE overlay or
image is needed. Bootstrap associates `fake-ce:18001` with the existing MAS. SHADi
uses the same bootstrap and address. Both profiles retain the same NOA CE registration identity. Native Envoy's policy permits
moderator delegation, specialist MCP and registered agents' model access.

For an explainable block, append an operator suspension rule to a mounted local
policy copy, then restart the CE:

```json
{"id":"NOA_AGENT_SUSPENDED","effect":"DENY","reason":"Schedule agent is temporarily suspended by the operator","destinations":["noa-schedule-agent"]}
```

From the repository root, after saving a successful native UI response:

```sh
python3 demos/docker-compose/noa/verification/reference_ce.py \
  --allow-response /absolute/path/allow-response.json \
  --policy-file /absolute/path/.local/poc/poc-policy.json
```

The opt-in driver checks native execution, exact received callbacks and findings;
it temporarily suspends the schedule agent, proves HTTP403 through Envoy/CFN,
checks the DENY finding and absence of destination spans after a bounded wait,
then restores policy and restarts the CE. This is integration/operator-policy
qualification. Earlier qualification
artifacts retain their original names and describe the images used in those runs.
