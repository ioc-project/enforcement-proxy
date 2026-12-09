# A2A response authorization — final review

Review date: 2026-12-02. Scope: effective PR #413 working tree after integration
with `origin/main` at `2dcd1b023cb808ec81098be0b8ee98c457f9a551`, plus the local
`cognition-fabric/samples/demo-ce` changes. The findings below describe the
2026-12-02 review; the 2026-12-03 fixes and their validation are recorded separately
below. Runtime qualification remains limited to the campaigns explicitly listed.

## Findings

1. **P1 — Legacy demo policies remain enabled for response enforcement.**
   Sample Compose (`demos/docker-compose/example-mas/scripts/run.py:260`) and
   Sample/NOA Minikube
   (`demos/mini-kube/example-mas/scripts/settings.py:89` and
   `demos/mini-kube/noa/runtime/settings.py:111`)
   enable `A2A_RESPONSE_ENABLED`, but their reverse-edge rules still use
   `a2a_message_input`. The new CE selects only `a2a_response_output` rules for
   response phase and denies when none match. Benign upstream executions therefore
   return HTTP 403. Migrate and qualify these profiles, or keep the gate disabled
   until qualified. Tracked by `lotg`; prior Sample-default work remains in `3g4f`.

2. **P2 — Repeated JSON decoding changes the text being evaluated.**
   `cognition-fabric/samples/demo-ce/internal/engine/evidence/correlation/output.go:155`
   decodes up to four times, while the SDK serializes returned text once. Literal
   text `null` becomes an empty string on the second decoding and bypasses a deny
   pattern `null`. Text containing literal quotes also loses them and can bypass
   an anchored rule. Decode only the SDK wrapper and preserve the actual returned
   text. Tracked by `imz3`. No SDK or CFN changes are needed.

## Reproduction and limits

Independent read-only reviews covered the proxy and CE. No additional actionable
finding was identified in the Envoy response buffer, cancellation, admission bounds,
SDK reference reuse or informational-header fence within the documented scope.

The findings were then reproduced against the actual CE engine using Go's `-overlay`
option. Repository source files were not modified:

- `TestReviewDefaultDemoPoliciesAllowBenignResponses` loads the three actual demo
  policy files and provides valid controlled SDK output. All three cases return
  `DECISION_DENY` with the explicit missing-`a2a_response_output` reason.
- `TestReviewLiteralOutputMustRetainContent` tests SDK-serialized literal `null`
  and quoted text. Both cases incorrectly return `DECISION_ALLOW` despite matching
  their deny expressions.

Overlay source, configuration and failing regression logs are retained in
`integration-results/review-main-20261202/`. These failures are intentional review
reproductions and expose gaps in the existing suite. Earlier
[NOA Compose qualification](noa-sdk-agent-output.md) remains evidence for its tested
cases; it does not establish correctness for the newly discovered cases. No live
Sample or Minikube deployment was changed during this review.

The integrated tree passed `make build test`: Go packages passed, followed by
909 Python tests in 701.352s with four skips and no failures. The run used Python
3.12 and `DEMO_CE_TEST_IMAGE=ioc-demo-ce:sdk-agent-output`; its log is
`integration-results/review-main-20261202/build-test.log`. The ordinary suite's
success does not supersede the five failing review regression cases described
above. Documentation consistency, staged Beads verification and Git whitespace
checks also passed.

## Fixes — 2026-12-03

The pending local merge was advanced to main
`f15ea7b51605284c5597fb79db52b50b75f34d3e`, preserving the complete working tree and
Beads in `../.local-backups/proxy-fixes-20261203T092946Z/` first. The newer main
commits did not change the authoritative Beads snapshot.

- **P1:** Sample Compose, Sample Minikube and NOA Minikube now default to
  `A2A_RESPONSE_ENABLED=false` in their launchers and environment templates.
  Request enforcement is unchanged. An explicit owner override still applies and
  requires a compatible CE, migrated `a2a_response_output` rules and profile
  qualification. NOA Compose stays enabled. This fixes unsafe/incompatible
  defaults; it does not claim those other profiles were migrated or qualified.
- **P2:** the CE decodes at most one JSON string wrapper. Returned `null`, literal
  quote characters and empty text reach the content rules unchanged. Permanent
  engine tests use the SDK's single serialization and exercise both missed blocks
  and an erroneous block caused by removing intentional quotes.

The default-setting tests first failed in four cases, then all 97 relevant
launcher/rendering tests passed. The CE regressions first reproduced three wrong
decisions, then its full Go suite, engine/SCOPE-reader race suite and `go vet`
passed. Independent follow-up reviews confirmed both findings resolved and found
no new actionable issue in these fixes. A
local image was built as `ioc-demo-ce:sdk-agent-output-literal-fix`, digest
`sha256:c95e064bbb96fe38ffc42ffec52ce036f2c51f46bc9841c22e23ab94ab19c850`.
Logs are retained in `integration-results/fixes-20261203/`.

The integrated proxy tree passed `make build test`: Go packages passed and
910 Python tests completed in 651.828s with four skips and no failures. This run
used Python 3.12 and `DEMO_CE_TEST_IMAGE=ioc-demo-ce:sdk-agent-output-literal-fix`;
the complete log is `integration-results/fixes-20261203/proxy-build-test.log`.
Documentation/Beads consistency, the staged 482-record snapshot against the
current main baseline, and Git whitespace checks also passed.

The former NOA Compose containers and original CFN/application/plugin images were
no longer present in Docker on this date. Consequently no live NOA, Sample or
Minikube response campaign was rerun for these fixes. The previous live evidence
is dated evidence, not a new claim. SDK and CFN source remain unchanged; no image
was pushed.

## Main and Beads reconciliation

The branch's source changes and all Demo CE files were backed up before Git
integration. The complete 26 MiB embedded Beads database, metadata, original task
snapshot, worktree/index patches and untracked files are retained under
`../.local-backups/proxy-main-review-20261202T082342Z/` (relative to the repository).

Main integration used `git merge --no-commit --no-ff origin/main`. The two historical
Sample validation sections were both preserved; generated-page conflicts were
resolved through the generator. The temporary stash was reapplied and then removed
after verification; the complete backup remains available. A byte-level
comparison confirmed preservation of all 33 local proxy files untouched by main
and all local Demo CE files; overlapping documentation was merged or regenerated.

The official Beads sync established the 472-record main baseline with its own
backup. Eight reviewed local-only records were replayed, with no main record
overwritten. Canonical comparison verified all 480 records and every field and
relationship before guarded export. The two new review findings bring the current
snapshot to 482 records. `tbe5` remains closed; `lotg` and `imz3` were closed after
their fixes and regression checks on 2026-12-03. `3g4f` remains in progress for
Sample policy migration and live qualification.

The PR already targets main and remains draft. Only its `code-reviewed` label was
updated as required by the review workflow; no GitHub comments were posted. The
integration and reviewed proxy fixes are included in the local merge commit at
the user's request to align the PR with main. Demo CE changes remain local and
uncommitted. No code or image was pushed; updating the remote PR requires an
authorized push of the feature branch.

## Review after the typed CF contract merged, 2026-12-09

The proxy uses the API and CFN from the merge of CF #197, `c5bf267de54b`.
The disposition and audit retain the initiating caller and callee in both
phases. The response carries A2A and RESPONSE and reuses the SDK request
references. Pre-call clients that omit direction continue to send REQUEST.

With the rebuilt plugin and Envoy contrib v1.38.0, the downstream socket
received zero bytes while the controlled CF decision was pending in all nine
cases. These covered ALLOW, BLOCK, a decision timeout, informational headers
and four concurrent calls with independent decisions. The response unit suite
also covers the body limit before copying a frame and an empty final callback.

The [Demo CE PR](https://github.com/ioc-project/cognition-fabric/pull/201)
records the separate NOA Compose end-to-end run with the compatible CE.
That run predates the CF #197 merge. Qualifying an image for deployment requires
a Demo CE that evaluates the typed return path against the server's SDK output.
