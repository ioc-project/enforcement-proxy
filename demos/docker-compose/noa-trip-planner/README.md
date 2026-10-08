# NOA Trip Planner - SHADi and Envoy

Keep the existing NOA UI, real planner dependency and caller instrumentation.
The caller publishes the proposed A2A item to OXP, then asks its private trusted
host to send directly to the planner host over SLIM.

## Ownership and Limits

Only the caller -> planner A2A edge is sender-authorized. The planner host invokes
the existing NOA HTTP adapter after verifying destination/signature/membership.
There is no CF receiver gate. NOA's internal LLM/tools are not governed by this
ingress profile. This is not a claim of full NOA sandbox isolation.

The Go adapter uses mTLS identity binding and the shared CF/journal/controller.
It does not publish content or query OXP. Replies use linked response records;
authorization does not assert that NOA executed.

## Start

Configure the real CF deployment `.env` and NOA LLM access. Copy this directory's
`.env.example` to `.env`. An accessible OXP API image is required.
Export `GITHUB_TOKEN` for the private CF Go module. Sibling path overrides:
`DEMO_CFN_DEPLOYMENT_ROOT` and `DEMO_CFN_SOURCE_ROOT`.

```sh
make demo-noa-up
make demo-noa-verify
ADAPTER=envoy make demo-noa-up
ADAPTER=envoy make demo-noa-verify
make demo-noa-cf-stop
make demo-noa-cf-start
make demo-noa-down
```

NOA UI: http://localhost:18090. Explorer: http://localhost:18091.

## Qualification

`make demo-noa-qualify` verifies real allow/block scenarios, exact proposed
activity trace/span in OXP and ClickHouse, CF disposition and independent
NOA HTTP-attempt counters. It no longer treats an authorization record as
an applied execution outcome. Historical relay evidence remains readable.

### Verified Local Run - 2026-10-06

That historical relay run does not qualify the sender-host migration.
See git history for its original report.

### Current Two-Profile Setup

This ingress profile is separate from [internal A2A](../noa-a2a/README.md).
Real CF/OXP/NOA allow, block and CF-outage qualification passed on 2026-10-08.
See [shared evidence and limits](../../shared/README.md#sender-qualification---2026-10-08).
The existing Go caller/planner applications serve both flavours. SHADi uses the private
sender socket and public AgentVerifier; Envoy uses HTTP/mTLS through its existing
Go/Wasm filter with caller/upstream network separation. `ADAPTER` defaults to
`shadi`; use the same value for up/verify/cf-stop/cf-start. Switching retains data.
For an outage check, stop CF, obtain the exact execution containers with
`bash scripts/demo.sh noa execution-containers`, then run
`python3 demos/shared/qualify_sender.py noa --adapter "${ADAPTER:-shadi}" --containers "$IDS" --scenario outage`.
Restore CF with `make demo-noa-cf-start` afterward.
[Sender contract](../../../docs/specs/shadi-verifier.md).
