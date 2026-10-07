# Local validation

The latest cross-demo qualification is recorded in
[Shared demo validation](../../shared/VALIDATION.md). Older runs below are
historical evidence, not verification of subsequent changes.

## Main alignment: 2026-10-07

PR head `9c4c3383610f08c6166715d744e230657fc26b26` aligned locally with main
`e1a7bf6`. Historical runs below predate the activity-reference/OXP contract and
must not be treated as verification of this updated flow.

Changes preserve main's five-field CFN reference, activity audit/filter, NOA
profiles and `demos/docker-compose` layout. The trusted host publishes a proposed Python
OTel SDK activity before either gate; Go preserves that reference without
publishing activities or reading OXP. Audit span field 23 and authorization field
24 coexist. The normal demo BLOCK now uses OXP content, with an independent
add-only receiver-denial fault fixture.

Verified in an isolated checkout:

- `make build`, `make test`, `go vet ./...`, targeted Go race tests and `buf lint`.
- `make docs-beads-check`; protobuf and OpenAPI/TypeScript generation.
- Both Financial Compose profiles plus existing SRE/NOA configuration checks.
- Python image build and 13 application tests, including real SDK context,
  canonical message/hash binding, failed export/lookup and bounded visibility.
- Pinned SHADi image build, including three Rust host tests.
- Explorer build, lint and 14 Playwright tests (authorization and main filters).
- Real isolated PostgreSQL 17 tests with `TEST_POSTGRES_DSN` and `-race`:
  migrations, authorization/activity round-trip, HTTP/gRPC filters and metrics.
- Shared Fake CE/OXP tests, including preservation of main's content-policy
  behaviour and receiver fault injection that cannot allow missing/blocked context.

Both full live Financial suites subsequently passed on 2026-10-07 with real
CFN, official OXP API image `0.0.1-147-g340f9c22`, PostgreSQL, MCP and LLM calls.
SHADi passed six authorization records/three agent executions, content denial
and receiver fault denial with zero executions, concurrent requests, CF outage,
mTLS/identity checks and all three workers' kernel sandbox probes. Envoy passed
three records/three executions, content denial with zero executions, concurrent
requests, CF outage and mTLS/identity checks. Both verified native ClickHouse
trace/span pairs, OXP scope, SDK provenance and the exact received payload/hash.
Representative SHADi allow/block traces: `0a8feb28822d4ad28a1a8e6e18920c21`,
`d305813c4c1244358bd17e817763c336`; receiver denial:
`32124354642823086bb26a761c95bdb4`. Envoy allow/block traces:
`2b0bab79677643668532f318419d49fc`, `77f419134fbf4bf392217fd9d3777467`.

Fresh-volume testing found and fixed the Financial launcher's missing official
ClickHouse schema initialization and missing explicit demo-image platforms.
The verifier now parses SHADi's actual verified L9 TaskEnvelope display before
comparing its JSON payload. Explicit main-style `container_name` values are
preserved; new services use the same `ioc-scale-demo-*` convention. Launcher,
Compose and Financial evidence regression suites passed 42 tests at this stage.
Subsequent SRE/NOA live qualification is recorded in the shared validation report.
The Explorer retains its pre-existing, non-failing bundle-size warning.

CI now builds/tests this pinned SHADi host and Python activity flow separately;
this local check does not claim a successful GitHub Actions run.

## Rebase and new Explorer: 2026-10-02

Rebased on main `4f3958c60c1f32ecea3972331948d26284d93842` and rebuilt both
adapter profiles. The Financial demo now uses main's `frontend/` Explorer and
controller APIs instead of the SRE audit-only UI. Hook records retain the
sender/receiver authorization labels and "Execution not observed" distinction;
Envoy records keep their existing outcome semantics.

Both complete live verification suites passed again with real CF, PostgreSQL
and LLM calls: normal execution, denial before execution, concurrent trace
isolation, CF outage/recovery, authenticated caller binding and profile
isolation. SHADi also passed independent sender/receiver denial and all three
workers' TCP/credential/parent-environment probes. Shared audit data survived
profile switches.

Representative traces from this run:

- SHADi normal: `fdabf7fbe5a64ef780a301f3f91a36cf` (six records, three executions).
- SHADi sender denial: `4ff952d5abc13cf72edd321d9b4a98b9` (zero executions).
- SHADi receiver denial: `77867dd2fda4a953e117841f3d2d7c6c` (zero executions).
- Envoy normal: `97fe6be164fd449583ac425a1278cb79` (three records, three executions).
- Envoy denial: `f149965728515ca8d8fc9a35f98a64de` (zero executions).

Validation also passed `make build`, `make test`, `make proto-lint`,
`make docs-beads-check`, `make frontend-build` and `make frontend-test`
(12 Playwright tests). Go protobuf and TypeScript clients were regenerated
through the repository targets. Real PostgreSQL tests cover authorization
round-trips and confirm that a CF allow at an authorization gate does not count
as an applied allow or completed execution. The production Explorer was checked
against live metrics, audit detail and receiver captures, including a mobile
viewport. The frontend build retains its non-failing bundle-size warning.

## Initial implementation: 2026-10-01

Tested on Docker Desktop Linux ARM64 using this branch's images, real CF management
and CFN services, the existing deterministic demo CE, PostgreSQL 17 and a configured
real LLM. SHADi was fetched from GitHub at the pinned experimental commit
`ae3be834c8203e339403c2600cd082d3d0f62a3d`, not from the sibling PoC checkout.

## Results

| Check | Envoy | SHADi |
|---|---|---|
| Normal Financial request, three agents execute once | Pass; three audit records | Pass; six authorization records |
| Block before protected execution | Pass; zero executions | Sender and receiver independently pass; zero executions |
| Two concurrent requests keep separate traces | Pass | Pass |
| CF unavailable fails closed, then recovers | Pass; zero executions | Pass; zero executions |
| Missing client certificate rejected | Pass | Pass |
| Forged source / unauthorized route rejected | Pass; zero executions | Pass; zero executions |
| Worker TCP connect/bind and credential/parent-env probes | Not a containment profile | Pass for all three workers |
| Real controller and PostgreSQL evidence | Pass | Pass; applied/upstream remain unspecified |

Representative normal traces: Envoy `1c5cb81fa3374402aa9f09302c7a4232`,
SHADi `b94cd551c8554a72be4f1ee4a8b273ad`. The SHADi receiver-only denial used
`329056a96529f576d33edabfaa9278b1`. Identifiers refer to this disposable local run.

Switching Envoy -> SHADi -> Envoy removed the previous adapter-specific service
without deleting audit records. The existing Chat UI completed a real task through
SHADi. The shared audit page displayed sender/receiver authorization and
"Execution not observed". Desktop and mobile layouts were inspected; the wide
audit table scrolls within its panel on mobile.

Additional checks: `make build`, `make test`, `make docs-beads-check`, generated
protobuf via `make proto-generate`, targeted Go race tests, real PostgreSQL
append/get/list round-trip, Rust host tests, Python SDK/polling tests, shared demo
CE tests, audit UI tests/lint/build and Chat UI tests/lint/build. The existing Chat
UI has one non-failing fast-refresh lint warning. The separate native relay/SRE
was not redeployed; its ordinary regression tests and Compose checks passed.

## CF validation environment

CF source checkouts used:

- Deployment: `db0bdaed34a4f826880a7c943997000271588944`.
- CFN: `141bcf7f19193427e002de15e25c1caca32eba8c`.
- Management: `a39ea7bc31e8fc8ee21939ac6c7b3ab9e7703eeb`.

The private registry returned HTTP 403, so management and the AgensGraph database
were built from those sources for validation. Their image overrides exist only
in the disposable CF checkout. That deployment revision also has a stray `done`
in `scripts/ensure-databases.sh`, which was removed there to let its health check
run. Neither workaround is a change to CF in this PR. A normal launch requires a
working CF deployment and access to its images, as described in the README.

## Limits

This is authorization evidence, not agent-execution or response telemetry.
The current demo CE reads proposed activity content from OXP and applies
deterministic fixture rules; it is not a semantic or production CE. MCP/LLM
traffic is functional but unmediated. Journal delivery remains best effort; zero
missing records in these tests does not establish losslessness. SHADi hooks are
an unmerged experimental dependency, and its native transport emits a warning
about the server/header-MAC default mismatch. Tested kernel restrictions, mTLS,
DID verification and MLS do not constitute production security qualification.
