# NOA trip planner through AgentBridge

This white-box demo calls the real NOA app supplied by the sibling
`ioc-scale-cf-deployment` checkout. It does not replace NOA with a fake planner.

The caller publishes the exact proposed A2A message through the Go OTel SDK and
OTLP collector, waits for OXP API visibility, then sends that same message over
SLIM to AgentBridge. AgentBridge holds it and sends the activity trace/span
reference to CFN. CFN invokes the shared gRPC Fake CE, which retrieves the scoped
activity from OXP and applies a deterministic content rule. Only an allow lets
the adapter call the real NOA `POST /ask`.

## Ownership and limits

The caller creates the activity IDs using OTel, preserving an existing incoming
trace and creating a distinct child activity span. Both the Observe message
carrier and SLIM metadata carry that reference. The backend preserves it; it
does not publish activities or read OXP. This is white-box application-side
instrumentation, not the deferred AgentBridge black-box work.

The policy applies only to the configured `noa-planner` destination. It blocks
mentions of API keys, passwords, credentials, secrets, tokens and the Portuguese
variants in the shared Fake CE rule. This narrow fixture can produce false
positives; it is not CASA or general semantic authorization. UI examples only
fill the question and cannot select a decision.

The readiness gate is bounded at three seconds, separately from the CF decision
timeout. This does not qualify ADR36's single end-to-end budget. Publisher
attributes are not authenticated lineage; raw DB correlation in qualification
does not establish a production integrity guarantee. SLIM MLS and native source
authentication are disabled in this local profile. NOA's internal tools, agents,
LLM calls and telemetry are outside this external-delegation enforcement route.

## Start

Prerequisites: Docker Compose with `!reset` support, configured sibling CF
deployment `.env`, private module/GHCR access, and a working NOA LLM gateway key.
Configure this demo's `.env` from `.env.example`; do not publish its values.
The normal overlay shares project/service names and audit ports with the other
demos. Do not start it over an active demo without explicitly arranging the
switch or an isolated overlay.

```sh
export GITHUB_TOKEN="$(gh auth token)"
make demo-noa-up
make demo-noa-verify
```

The normal UI is http://127.0.0.1:18090. The adapter preserves the question and
conversation ID, sends one HTTP request without retries, and exposes an
independent HTTP-attempt counter at `/stats`. NOA upstream failures are distinct
from policy denials. Capture and mediated body limits are both 65,536 bytes.

`make demo-noa-cf-stop` explicitly stops the shared CFN and must not be used while
other demos depend on it. `make demo-noa-reset` explicitly truncates the shared
demo audit table. Neither is used by the allow/block qualifier. No validation
requires deleting volumes.

## Qualification

```sh
make demo-noa-qualify
# For an isolated UI:
NOA_DEMO_BASE_URL=http://127.0.0.1:18094 make demo-noa-qualify
```

The qualifier invokes the real NOA/LLM once and never stops shared services.
It verifies allow/block, independent HTTP-attempt deltas, final audit records,
OXP API scope, native ClickHouse trace/span IDs, exact held-message bytes and
SHA-256, SDK resource identity, and preserved trace/new child span behavior.
Image IDs, revision/dirty state, responses and raw evidence are saved under the
ignored `integration-results/noa/` directory. Do not run with concurrent NOA
traffic: the counter is global and the audit lookup reads the latest 100 entries.

Optional environment: `OXP_API_BASE_URL`, `OXP_CLICKHOUSE_CONTAINER` and
`NOA_EVIDENCE_CONTAINERS` (space-separated container names).

### Verified local run — 2026-10-06

Run `noa-qualification-095ef6c4-0b82-4037-be0c-daf45e519317` passed with current
uncommitted source on base `3cdd915`, real deployment NOA, real CFN/OXP and the
shared deterministic gRPC CE. Allow returned 200 with one NOA HTTP attempt;
block returned 403 with zero attempts. Both matched the exact audit-held bytes
and hash in OXP and raw ClickHouse. They shared a trace with distinct activity
spans; the block span's native parent was the allow span.

Run `noa-negative-5229559d-511b-426e-af58-267ae2242e9c` passed controlled failures
using an isolated caller/bridge: inaccessible OXP returned 503
`CONTEXT_UNAVAILABLE` before submission, and inaccessible CFN returned 503
`DEGRADED` with correlated audit/DB evidence. Both had zero NOA attempts.
Only isolated NOA endpoints were changed and restored; shared CFN/OXP were
never stopped. The restored route was checked with another blocked request.

The historical isolated UI for these runs was http://127.0.0.1:18094. Financial/SRE services and
all volumes were preserved. The shared Fake CE was updated with explicit user
approval. These are bounded local integration results, not a released-version,
production, internal NOA, full ADR36, CASA, MLS or bypass-resistance qualification.

The September pre-ingestion-registry demonstrations on
`feat/noa-content-policy-demo` are historical, different profiles; their evidence
does not qualify this OXP flow.

### Current two-profile setup

The current supported ingress UI is http://127.0.0.1:18090. The earlier isolated
NOA containers on port 18094 were stopped because they reused the supported
profile's SLIM identities and Docker aliases, causing requests and counters to
reach different adapters. Do not run both ingress variants simultaneously.
No containers or database volumes were deleted.

The separate [internal A2A profile](../noa-a2a/README.md) uses unique SLIM
identities and its own transport network, and can run alongside this demo.

Current run `noa-qualification-4df00642-1a81-407b-9785-33e8eee9b7f8` passed
on port 18090 with the second A2A demo running: allow 200/+1 real NOA call;
block 403/+0. Both final audit captures matched the OXP API and native
ClickHouse trace/span pair, exact held bytes and SHA-256.
