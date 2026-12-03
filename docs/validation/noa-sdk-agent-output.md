# NOA Compose — SDK agent.output response authorization

Validation date: 2026-11-27. This qualifies the local working-tree implementation of
[ADR 0051](../decisions/0051-sdk-agent-output-response-authorization.md), not a pushed
release, Minikube, Sample MAS or production deployment.

## Result

| Check | Observed result |
|---|---|
| Real NOA request and response ALLOW | HTTP 200; specialist executed once |
| Request content BLOCK | HTTP 403; specialist did not execute |
| Response content BLOCK | HTTP 403; specialist executed once; original answer withheld |
| Policy restored | HTTP 200; response delivered again |
| Concurrent calls | Two waves of four calls to Schedule Agent, one trace/session; eight distinct request anchors and server completions; six HTTP 200 and two HTTP 403 |
| Concurrent content isolation | Each SDK output exactly matched the delivered artifact or blocked response's local audit capture; CL101 output rule affected only its own calls |
| Response deadline | Temporary 100ms hold returned HTTP 403, `posture=fail_closed trigger=cf_timeout`, delivery NOT_CALLED; specialist executed once |
| Deadline restored | 20s hold restored; HTTP 200 recovered |
| No response publication | Zero `envoy_boundary` activity events in the concurrent session; `BOUNDARY_ACTIVITY_ENABLED=false` |
| Wire barrier | Actual Envoy: nine ALLOW/BLOCK/timeout/informational/concurrent cases; zero downstream socket bytes while response disposition pending |
| Negative control | Deliberately enabling informational forwarding caused the wire test to detect leaked bytes before the decision |

All four concurrent calls overlapped for 8.986s in wave one and 6.027s in wave two.
Persisted CFN CE audits independently confirm `SDK_AGENT_OUTPUT` passed for all
eight request spans: six returned `ACTION_ALLOW` and two returned `ACTION_BLOCK`
because of `SDK_OUTPUT_TRAIN_NUMBER`, with complete context in every case.
The concurrent diagnostic client flushes its request logs and waits two seconds
before sending to isolate response correlation from request ingestion. The four-case
native NOA campaign uses the unchanged application's ordinary SDK client without
that diagnostic pre-send flush. Neither changes SDK implementation or server behavior.

The live timeout case initially failed a diagnostic assertion looking for the word
`deadline`; the correct existing audit category is `cf_timeout`. The saved real HTTP
403/audit evidence was revalidated against that category, and live recovery was then
run after restoration. No production code fix was needed for that assertion.

## Runtime and evidence

Only Demo CE and the Envoy Go plugin were rebuilt. The NOA application and SDK were
not rebuilt or edited; both moderator and Schedule Agent retain installed SDK 1.1.1. All tracked changes in cognition-fabric are confined to
`samples/demo-ce`; CFN source and API definitions remain unchanged. The same CFN
container remained running, with unchanged start time and image
`sha256:e462738107171798eb86fad63b10b4b15d78fa7a7730b940406b8172f349e423`.

Local images:

- Demo CE: `ioc-demo-ce:sdk-agent-output`, image `sha256:55e81a212aff64a7542f7aad281298be2cdd19c506e0353db4b9f5f6a2b695af`.
- Plugin: `ioc-enforcement-sidecar:sdk-agent-output`, image `sha256:b40a7a0bddac1bdc410b4d411018a7af469651174107b578b34653b9cde880b2`.
- Existing Envoy runtime: `sha256:4870b281d0480236587e776b1c5fcafd99d3903a6d3df756b85ab6539900b018`.

Budgets: Envoy response hold 20s, response capacity 32, CF RPC 15s, CE context wait
12s. The response reader retries until its deadline, independently of the legacy
request reader's attempt cap. Existing native body/stream limits still apply.

Evidence under `integration-results/noa/`:

- `noa-response-gates-f0d0718c-5383-43c2-a7fc-eae3f444f786/evidence.json`: four real NOA cases, counters, linked CFN audits and restored policy.
- `sdk-output-concurrent-8be71c3176dc47d08b45b87ff614015e/`: client wire records, SDK/SCOPE events and spans, independent correlation, proxy audit records, persisted CE checks in `ce-decisions.json`, reproduction scripts and `verification.json`.
- `sdk-output-timeout-472e2da124e24fe8ab86eb8b810fc03b/evidence.json`: timeout, restored owner settings and live recovery; `campaign.py` reproduces the bounded override.
- `noa-response-barrier-adb8f59a4f/evidence.json`: zero-byte native decision barrier.
- `noa-response-barrier-b8765337a7/evidence.json`: informational-header negative control.

Private local settings/backups and the service-only Demo CE Compose override are in
`demos/docker-compose/noa/.local/sdk-output-validation/`. The final running state uses
the new local CE/plugin, the output selector, ordinary response policy and the 20s
budget. CFN and SDK remain unchanged. Nothing was committed or pushed.

## Resumed verification — 2026-12-02

The working trees and local CE/plugin images were preserved across the interruption.
The temporary full-suite log was gone, so automated checks were restarted with logs
retained under `integration-results/noa/sdk-output-final-checks-20261202/`.

The first live request failed closed before reaching Schedule Agent. Docker had
restarted with `ioc-scale-demo-noa-event-exporter` stopped; collector logs showed
DNS failures for `event-exporter:4417`, and the CE exhausted its request-context
attempts. Starting that existing container restored ingestion without changing its
image or configuration. A retry during collector backoff also failed closed. The
SDK event subsequently became queryable from SCOPE with HTTP 200.

After ingestion recovered, the ordinary NOA campaign passed all four cases again:
request/response ALLOW, request BLOCK, response BLOCK, and ALLOW after restoring
the policy. Evidence is
`noa-response-gates-619b8cb2-3b01-4645-82ab-213c6075157c/evidence.json`.
No SDK, CFN, application or response-gate code changes were needed for this recovery.
The CFN image is still the digest recorded above; its process restarted with Docker.

Automated verification completed successfully:

- `make build` and `make test` in the proxy: Go packages passed; Python ran 884
  tests in 765.683s, with four skips and no failures.
- Demo CE `go test ./...` and `go vet ./...` passed.
- Race checks passed for the proxy Envoy/runtime configuration/CF client packages
  and Demo CE engine/evidence/SCOPE reader packages. Proxy changed-package vet passed.
- The actual Envoy plugin build and nine-case native wire barrier were qualified
  on 2026-11-27; production source and plugin image are unchanged since that run.

The full proxy suite used Python 3.12 (with PyYAML) and
`DEMO_CE_TEST_IMAGE=ioc-demo-ce:sdk-agent-output`. The new NOA output selector
requires the matching local Demo CE: the currently published older CE does not
support it. Earlier runs exposed the missing Python dependency, obsolete response
audit fixtures and the old CE image; the final run includes the corrected fixtures
and explicit local image selection. No images were published.

`make docs-beads-check` and both repositories' `git diff --check` passed. The
initial Beads export refused a newer main snapshot. On 2026-12-02, authorized
reconciliation preserved all 472 main records and eight branch records exactly,
including closed task `tbe5`, through a complete backup, official main sync,
reviewed replay and guarded export. The [final review](a2a-response-final-review.md)
subsequently found two issues outside the passing NOA cases. Their 2026-12-03 fixes,
automated regressions and current live-validation limits are recorded in that
review report; they do not extend this earlier campaign's scope.

## Scope

The CE evaluates the SDK agent text, not the entire HTTP JSON or headers. This
qualification checks equality with NOA's artifact text. The reader accepts exactly
one direct A2A server handler and one direct agent completion; missing, conflicting,
ambiguous, unsupported or late evidence fails closed. Streaming, arbitrary wrappers,
reused request identities across retries and nested/multiple agent outputs are outside
this qualification. Trusted SDK telemetry is assumed; causal correlation is not event
publisher authentication.

Run the ordinary NOA `verification/responses.py` campaign with the canonical identity
file and Compose project, and `make integration-response` with the built plugin and
qualified Envoy image. Concurrent/timeout reproduction scripts are retained alongside
their complete local evidence. Old ADR 0050 Sample/Minikube results do not qualify the
new SDK-output reader.
