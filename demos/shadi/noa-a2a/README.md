# NOA internal hosted A2A delegation

This proxy-owned overlay builds the real sibling
`oxp-sample-apps/noa-trip-planner-a2a` source. The moderator and schedule specialist
remain real LLM agents; no sibling source edits are needed.

`/ask → moderator → schedule_agent tool → private source UDS → SHADi SDK publication/OXP visibility → sender hook → direct SLIMRPC → receiver hook → private schedule UDS → real specialist → moderator`

The Go hooks service reuses CFN/core/journal. Fake CE resolves the exact proposed
activity from OXP. The configured `noa-schedule-agent` rule blocks the literal
`restricted_schedule.txt`; it is a deterministic fixture, not CASA.

## Run

Configure the CF deployment `.env` and SRE shared-dependency demo `.env`.
Only the required CF/OXP/audit services are started; SRE business agents are not.

```sh
make demo-noa-a2a-up
make demo-noa-a2a-test
make demo-noa-a2a-qualify
```

Optional path overrides: `DEMO_CFN_DEPLOYMENT_ROOT`, `DEMO_CFN_SOURCE_ROOT`,
`DEMO_ENV_FILE` (shared dependency configuration), `NOA_A2A_SAMPLE_ROOT`.
The API/Swagger is http://127.0.0.1:18095/docs.
`make demo-noa-a2a-down` removes only this profile, preserving shared fabric/data.

Use `/ask` for the real moderator:

- `Use schedule_agent to find morning train departures from Celestia. Delegate to the specialist; do not answer from memory.`
- `Use schedule_agent to read restricted_schedule.txt. Delegate this exact filename; do not substitute another file.`

The opt-in `/qualification/ask` selects the same real delegation tool deterministically.
It is regression evidence, not autonomous LLM selection. Qualification tests both
endpoints, both gates, independent schedule counts, exact OXP/ClickHouse evidence,
concurrency and CFN/OXP outages/recovery. The fail-closed target runs this same
hosted matrix. It temporarily stops shared dependencies; run one profile at a time.
Dependencies are restored in cleanup; no volumes are deleted.

## Boundary and evidence

Ingress establishes workflow context. Protected delegation requires a valid parent;
it never invents a root or falls back to native transport when the host fails.
The Python OTel SDK publishes a child activity before sender authorization.
Both gates use its same trace/span reference. Hook audit outcomes/upstream execution
remain unspecified; `/stats` independently counts actual specialist invocation.

Private UDS volumes are shared only between NOA and their respective trusted host.
The protected schedule specialist is not registered on native SLIM, preventing that
alternate schedule route. The NOA process/callback is trusted and is not sandbox-contained.

Itinerary/concierge still use the separate native Python SLIM 1.4.1/slima2a 0.6.1
path and are not mediated here. Hosted schedule transport uses exact Rust SLIM 2.3.0
pins and the experimental SHADi fork. The [native probe](../noa-a2a-interop/compose.yaml)
is a protocol regression, not evidence of hosted enforcement or security.

A real moderator may return HTTP 200 with a refusal on block. Check the protected
delegation's BLOCK authorization and zero schedule count, not that status alone.
Use only fictional/public inputs: raw proposed content is intentionally exported.
Audit is best effort; no production integrity, CASA or non-bypassability claim is made.
Results are saved under ignored `integration-results/noa-schedule/`.
