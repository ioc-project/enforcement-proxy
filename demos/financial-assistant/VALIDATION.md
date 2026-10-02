# Local validation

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
The CE makes deterministic metadata decisions, not content decisions. MCP/LLM
traffic is functional but unmediated. Journal delivery remains best effort; zero
missing records in these tests does not establish losslessness. SHADi hooks are
an unmerged experimental dependency, and its native transport emits a warning
about the server/header-MAC default mismatch. Tested kernel restrictions, mTLS,
DID verification and MLS do not constitute production security qualification.
