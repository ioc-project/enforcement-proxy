# Hosted demo validation — 2026-10-07

This report covers the alignment branch for PR #331, targeting the SHADi hook
branch in PR #323, based on merge `8b8b278` (main `e1a7bf6`, hook branch `9c4c338`).
The local follow-up changes were tested before commit. These are local results,
not a claim that GitHub Actions passed. The current workflow does not trigger
for a pull request targeting the hook feature branch.

## Execution profiles

`ADAPTER=shadi` is the default. SRE, NOA ingress and Financial also support
`ADAPTER=envoy`. Internal NOA schedule delegation remains SHADi-only and rejects
the Envoy selector. Existing explicit `ioc-scale-*` container names are retained;
profile switches remove adapter-specific orphan containers without deleting volumes.

| Profile | Allowed operation | Policy denial | Latest result |
|---|---|---|---|
| Financial SHADi | Six authorization records, three executions | Sender and receiver separately: zero executions | Pass |
| Financial Envoy | Three completed records, three executions | Zero executions | Pass |
| SRE SHADi | Two authorization records, one execution | Sender and receiver separately: zero executions | Pass |
| SRE Envoy | One completed record, one execution | Zero executions | Pass |
| NOA ingress SHADi | Two authorization records, one real planner invocation | Sender and receiver separately: zero executions | Pass |
| NOA ingress Envoy | One completed record, one real planner invocation | Zero executions | Pass |
| Internal NOA SHADi | Two authorization records per schedule delegation | Zero protected schedule executions | Pass |

Each full suite checks concurrent trace isolation, CFN and OXP outage with zero
protected execution, and recovery. OXP evidence is checked against the real
ClickHouse trace/span pair, SDK provenance, MAS/source/destination scope, and
the exact received canonical payload/hash. Financial uses the real MCP service
and configured LLM; NOA invokes the real planner and configured LLM. The internal
NOA suite additionally verifies live moderator delegation and exact execution
counts per allowed edge, not merely a nonzero count.

SHADi sender/receiver records are authorization-only: unspecified applied outcome
and upstream state must not be displayed as completed execution. Independent
destination counters supply execution evidence. Envoy HTTP 403 is classified as
policy BLOCK only for the filter's explicit `blocked by enforcement` response;
fail-closed enforcement unavailability is DEGRADED, not a policy decision.

## Representative runs

Evidence is emitted under ignored `integration-results/<profile>-<adapter>/<run>/`.
Financial emits its trace evidence in the verification output. Identifiers below
refer to this local deployment, not permanently hosted artifacts.

| Profile | Run / allow trace | Block trace |
|---|---|---|
| Financial SHADi | `a514917cd69b4debb92b6fbfe03f25f2` | `8cabc319301247c3b1a0b4de56242a72` |
| Financial Envoy | `f16824aca31948a7b417bee70cb8f438` | `f3d9071658d044008fd7558c415da049` |
| SRE SHADi | Run `0842150f-9064-4097-917f-ebca84993e62`; allow `89993f0f6d1f48ce842882c979ecadb0` | `85c0d6d7893b465bb2c5884862e7767a` |
| SRE Envoy | Run `ee98aa3c-e19a-49d8-a41f-0008b0929741`; allow `36cdec6293154350941f0c3cb75cf648` | `76b036b7cca3466dad302044fc26ab7e` |
| NOA ingress SHADi | Run `210e08a4-957c-4114-8547-6533ba13e7e7`; allow `3fe324f15049408b914a0f5dc043fca0` | `415fe527122f4d068bf2ba01102aef3a` |
| NOA ingress Envoy | Run `022fb8e7-6038-49ab-bfef-d6a83115d4f0`; allow `2c457579f59c4c71a6fccb405648e77d` | `ec94336959d442b183865073e6f1e184` |
| Internal NOA SHADi | Run `51c6bbb8-be6a-4881-8234-2fd7fb322492`; live allow `10afd90bc0a14373b537e475f92993ea` | Live block `7ac043494060447a93938dcc627f8b11` |

## Commands and supporting checks

With the environment files and deployment/source roots described in each demo README:

```sh
ADAPTER=shadi bash scripts/demo.sh sre up
ADAPTER=shadi bash scripts/demo.sh sre verify
ADAPTER=envoy bash scripts/demo.sh sre up
ADAPTER=envoy bash scripts/demo.sh sre verify
# Substitute noa for NOA ingress; stop the current demo before switching scenarios.
ADAPTER=shadi bash scripts/demo-financial.sh up
ADAPTER=shadi bash scripts/demo-financial.sh verify
ADAPTER=envoy bash scripts/demo-financial.sh up
ADAPTER=envoy bash scripts/demo-financial.sh verify
ADAPTER=shadi bash scripts/demo-noa-a2a.sh up
ADAPTER=shadi bash scripts/demo-noa-a2a.sh verify
```

Supporting verification passed: `make build`, `make test`, root Python tests
(50), shared hosted Python tests (31), Financial application tests (13), internal
NOA overlay tests (22), SRE UI tests (28) and NOA UI tests (15), with lint/build
for both UIs. Launchers and both adapter Compose configurations are tested.
Before the complete relay retirement, the separate native SLIM interoperability
regression passed; that historical result does not qualify hosted SHADi behavior.
The old Go relay, native fixtures/builders, obsolete Go demo agents and native
interop targets were subsequently removed on explicit user instruction. They
are no longer current executable tests. SHADi is pinned to
`ae3be834c8203e339403c2600cd082d3d0f62a3d`, Rust SLIM `=2.3.0`; the native
uncovered NOA Python itinerary/concierge path separately uses
`slim-bindings==1.4.1` and `slima2a==0.6.1`.

## Boundaries, fixes and limits

### Complete relay retirement follow-up

After the seven live profiles above, the old native Go relay and its exclusive
tests/builders/probes and obsolete Go demo agents were completely removed.
`go mod tidy` removed Go SLIM/A2A and their unused transitive dependencies.
Current hosted SHADi/Envoy business source, real Financial MCP and NOA's uncovered
Python itinerary/concierge legs were preserved. A regression checks that the
retired MCP integration selector is rejected before provisioning.

Fresh follow-up verification passed `make build`, `make test`, root Python tests
(50), shared hosted tests (31), `go vet ./...`, targeted Go race tests, docs checks,
Linux SHADi hook build/test stage and the actual Envoy c-shared ABI build.
The default integration runner passed fresh PostgreSQL and Envoy peer-binding
tests using `ioc-sidecar:retirement-test` built from the cleaned module; evidence
is under ignored `integration-results/relay-retirement/`.
Read-only review found no Critical/Important issues. The seven live E2E results
above precede these dependency-cleanup builds; they are not new E2E runs of the
rebuilt images. Native MCP release coverage remains a gap, not a claim of parity.

### Payload and runtime boundaries

SRE's host boundary test accepts exactly 65,536 canonical UTF-8 bytes and rejects
65,537 before authorization or execution. An initial SHADi run exposed overflow
when the worker echoed the full Unicode request into its response; the summary
is now bounded to 256 characters and the full suite passed on rerun. Hook JSON
and capture limits are separate from canonical payload size because escaped L9
display and metadata add overhead. Envoy payload/capture limits remain 65,536.

Responses are streamed with a cumulative 1 MiB bound; encoded responses are
rejected before buffering. NOA callbacks have bounded execution/cleanup.
Synchronous HTTP uses the full request budget for initial response headers,
then checks the body deadline between reads with at most one second of idle-read
grace. This is not a hard wall-clock deadline for trickling headers or arbitrary
custom transports. Real-socket delayed-header and stalled-body tests cover the
supported transport. Async schedule calls have an outer deadline.

The shared trusted host publishes proposed activity using the existing Python
OTel SDK before interception. Neither backend nor hooks become an OXP publisher
or reader. The deterministic demo CE reads content from OXP; this is not CASA or
semantic CE qualification. SRE Envoy models HTTP operations and makes no SHADi
worker containment claim. NOA HTTP/UDS callbacks are trusted-process integration,
not sandbox evidence. Audit remains best effort. MCP/LLM traffic is functional
but not all mediated. These runs do not establish production non-bypassability.

Pre-existing warnings remain: SRE npm dependency advisories, the Explorer bundle
size warning and the NOA LangChain beta warning. No sibling-repository changes
or named-volume deletion are included in this PR.
