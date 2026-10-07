# NOA ingress through SHADi or Envoy

This profile calls the real deployment NOA application and configured LLM.
It does not replace the planner with a fixture.

`UI → caller → Python OTel proposal/OXP visibility → sender hook → direct SLIMRPC → receiver hook → real NOA POST /ask → response`

Both gates call the Go `ioc-shadi-hooks` service and real CFN. The deterministic
Fake CE reads the scoped activity from OXP and blocks requests mentioning secrets,
API keys or credentials for the `noa-planner` destination. UI examples only set
the question; they cannot choose a disposition. This fixture is not CASA.

## Start

Configure the sibling CF deployment and this demo's `.env` from `.env.example`.
Docker, private module/GHCR access and working LLM credentials are required.
Credentials are never copied into the image.

```sh
export GITHUB_TOKEN="$(gh auth token)"
make demo-noa-up
make demo-noa-verify
make demo-noa-qualify

# Same real planner, UI and content policy over HTTP/mTLS:
make demo-noa-up ADAPTER=envoy
make demo-noa-verify ADAPTER=envoy
make demo-noa-down ADAPTER=envoy
```

The UI is http://127.0.0.1:18090. Path overrides are
`DEMO_ENV_FILE`, `DEMO_CFN_DEPLOYMENT_ROOT`, `DEMO_CFN_SOURCE_ROOT`.
The setup generates per-host operator mTLS/DID credentials. Hosted SHADi uses
the pinned fork and exact Rust SLIM 2.3.0 dependencies; it does not use the old
Go relay or a central SLIM node.

`ADAPTER=shadi` is the default. `ADAPTER=envoy` selects the shared Envoy
infrastructure and scenario HTTP overlay, using the same pre-dispatch publisher,
question/thread identity and real NOA `/ask` operation. The caller's network is
separate from the destination network; Envoy binds the client certificate URI
and upstream cluster to operator-owned CF identities. This is a bounded demo
HTTP route, not a production non-bypassability guarantee. Names and volumes
are preserved when switching flavours. The internal NOA A2A profile remains SHADi.

The caller preserves question/thread ID and workflow trace. Each delegation
creates a distinct child activity and exports the exact canonical message/hash
before authorization. Both gates carry the same activity reference. The
backend neither publishes activities nor reads OXP.

## Qualification

The shared verifier checks mTLS/forged route negatives, allow, sender/receiver
block, concurrent workflows, CFN/OXP outages and successful recovery. It correlates
durable audit, OXP API scope, native ClickHouse IDs, exact UTF-8 payload/hash and
Python SDK provenance. Independent HTTP-attempt counters increment immediately
before the actual NOA call, even if NOA fails.

The Envoy qualifier expects one completed mediation record per allowed operation,
one real planner attempt, and zero attempts on block/failure. It runs concurrency,
mTLS/identity/route negatives and both outages/recovery. Sender/receiver-hook
records and forced receiver-hook denial are only asserted for SHADi.

Run sequentially without concurrent demo traffic: the qualifier temporarily stops
shared CFN/OXP and restores them in cleanup. No volumes are deleted.
`make demo-noa-down` preserves data. Reset is explicit and clears shared demo audit.

Hook records represent authorization, not execution: applied outcome/upstream
remain unspecified. The actual HTTP-attempt delta is separate evidence.
NOA's trusted HTTP adapter, internal tools/agents and LLM calls are not sandboxed
or covered by this external boundary. The [internal A2A profile](../noa-a2a/README.md)
separately protects only schedule delegation.

`/stats` is available through the UI for execution evidence. Flow logs are in
`ioc-scale-demo-noa-caller`, `ioc-scale-demo-agentbridge` (now the hooks service)
and `ioc-scale-demo-noa-adapter`. Raw results are saved under
ignored `integration-results/noa-{shadi,envoy}/`. Envoy logs are in
`ioc-scale-demo-envoy` instead of the hooks container. Audit remains best effort; local mTLS/DID
checks are not a production non-bypassability or authorization-lineage claim.
See [Hosted demo validation](../../shared/VALIDATION.md) for the latest run matrix.
