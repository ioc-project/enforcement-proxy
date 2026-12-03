<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA Minikube validation

**Deployment migration note — 2026-11-26:** dated OXP runs below preserve the
versions and worker topology exercised at the time. The CF #139/SCOPE defaults
now use `ioc-analytics-api`, normalization only and the event exporter. Retired
worker/MCE observations are historical, not current startup requirements. See the
[current deployment contract](../../../../docs/dependencies.md#scope-cognition-fabric-integration);
these earlier runs do not qualify live behavior after this migration.

[Back to the run guide](../README.md)

Dated sections preserve the architecture, commands and results of each named run.
Earlier local journal/database and gateway evidence does not describe the current
direct-CFN runtime. These are native `make demo`/backend campaigns, not validation
of the generic setup CLI. Current commands and prerequisites are in the run guide.

## Public OpenShell Make launcher (2026-11-13)

The public `make demo name=noa adapter=openshell infra=mini-kube` path now owns
native application images, bootstrap, attachment, readiness, inspection,
verification and retirement. This is separate from the earlier generic backend
campaign below. It used the same isolated containerd/Calico profile, pinned
OpenShell v0.1.6 and Agent Sandbox v0.1.1, real CFN/OXP/CE revisions and approved
HTTPS model provider described below.

Public bootstrap produced a complete six-role canonical owner artifact and CE
policy. The final public `action=up` reused that artifact and completed with five
actual sandbox/supervisor pairs, routing-only caller and UI. The five source
Deployments stayed at zero replicas throughout; an explicit Deployment annotation
declares their desired native count. Native grants and the mounted immutable
registry must match current canonical member/provider IDs before ingress starts.

Public `action=verify` passed all 14 cases twice, including after the Service
lifecycle correction: complete NOA flow, concurrent A2A,
A2A/MCP/LLM ALLOW/BLOCK, direct TCP/alternate-route denial, middleware and CFN
outages, same-route controls and fresh recoveries. Independent execution receipts
and exact CFN readback verified 68 selected records per campaign, 136 total. The application-only
model receiver forwarded allowed requests to the actual HTTPS provider; analysis
workers retained their own provider configuration. These are selected inspected
HTTP routes, not direct opaque HTTPS interception or production qualification.

Live checks caught and corrected retained custom ServiceAccount aliases during
Helm upgrade and the MCP registry's valid `routes: null` representation. Both
ServiceAccount aliases explicitly select `default` for OpenShell sources, with
API-token automount disabled; the planner's containment checks are unchanged.
Lifecycle review also corrected adapter-mismatched `down` and transitions after
completed retirement. Full-suite testing caught and corrected a native Python
module name collision with the existing integration package.

A final public `down` → `attach` cycle retired all ten native Pods and created
ten fresh Pods with the same canonical artifact and source UID. Fourteen existing
CF/OXP/gateway/credential resource UIDs remained unchanged. Sandbox-owned workspaces
and session credentials follow native sandbox retirement. The five source
Deployments remained stopped. Focused `mcp-verify` then passed ALLOW/BLOCK and
read back its three exact CFN records. Consolidated independent CFN readback
retained all 345 selected records across the three earlier backend campaigns,
both public full campaigns and the final MCP run.

This cycle exposed Helm merging original Service selectors/ports into retained
native steering. Helm now preserves verified controller routing, and completed
`down` restores the owned original Services only after native cleanup and source
Pod absence. Foreign or mixed steering is rejected; interrupted cleanup resumes
from a journal tied to the original source and binding UIDs.

`make build` and `make test` passed: all Go tests and 661 Python tests, with five
declared skips. Public `doctor`, `images`, `config`, `status`, `logs` and
`execution-containers` passed;
the public render contains no Secret resources or configured model credential.
Source review found no remaining actionable issue. No decision timeout, activation
lease, TLS/JWT requirement or containment check was relaxed.

The full campaigns are retained locally in
`integration-results/noa-mini-kube-openshell-c67a6c8a319f48dd9c8cf5bd842dbc75/evidence.json`
and `integration-results/noa-mini-kube-openshell-afc1e88a1371429ca5494b41eccf6680/evidence.json`.
Final MCP evidence is in
`integration-results/noa-mini-kube-openshell-6b0147931598416f9687d4157f4ce855/evidence.json`.
Launcher logs, image provenance and source/PVC/credential UID proofs are under
`integration-results/noa-minikube-47d6fca-20261112/public-launcher-*`.

## Native onboarding and identity replacement (2026-11-13)

The 2026-11-12/13 campaign used a working tree based on proxy
`47d6fca27a21eebc6d98eb3adf4efedfc7ad16fa`, including the local fixes described below.
CFN source was `7e837dddfa86173ad95db723c6eb915a84e17633`; Demo CE source was
`9b4bd3ec14b01c785e738545ae8f09bd919b214d`. The approved synthetic travel campaign
used the real configured HTTPS model provider and `azure/gpt-4o`.

| Adapter | Bootstrap | Existing-ID reattachment | Automatic identity replacement |
|---|---|---|---|
| Envoy | Passed | Passed | Passed |
| SHADi | Passed | Passed | Passed |
| OpenShell | Passed | Passed | Passed |

Envoy and SHADi ran through the public NOA Make launcher on the isolated
`ioc-noa-47d6fca-20261112` profile, with Calico and Istio. Each run verified scoped
A2A/MCP ALLOW/BLOCK, CFN outage/recovery and independent audit readback. Direct
opaque HTTPS model traffic remained unmediated by these adapters; Envoy UI ingress
remained unmediated. The exact native Envoy Go/Wasm artifact chain passed its ABI check.

OpenShell used the existing generic `make minikube-deploy` backend on a separate
`ioc-noa-os-47d6fca-20261113` profile: Kubernetes 1.35.1, containerd 2.2.1, Calico,
Agent Sandbox v0.1.1 and pinned official OpenShell v0.1.6 images. Five actual native
sandbox/supervisor pairs passed physical containment and readiness qualification.
The Docker/CRI profile could not admit the required workload
`supplementalGroupsPolicy: Strict`; the containerd profile supported it. The public
NOA `make demo ... infra=mini-kube` launcher integrated only Envoy and SHADi at
the time of this backend campaign. The subsequent public launcher integration
is qualified separately above; these three runs qualify the generic backend.

All three OpenShell runs passed the same 14 cases: full NOA flow, concurrent A2A,
A2A content denial, MCP and LLM ALLOW/BLOCK, raw TCP/alternate-route denial,
middleware and CFN outages, same-route positive controls and fresh recovery calls.
An independent HTTP receipt receiver outside the sandboxes forwarded allowed LLM
requests to the real HTTPS provider and counted actual provider execution; blocked
requests did not advance it. This qualifies the selected inspected HTTP routes,
not direct opaque HTTPS mediation or universal non-bypassability.

Existing-ID reattachment created no additional MAS. Source-only identity updates
replaced all ten OpenShell workload/supervisor Pods while retaining the owner source
UID and controller process. Original bootstrap artefacts, CF PVC UIDs and credential
Secret UIDs were preserved. CFN readback retained all 176 selected records from
the six Envoy/SHADi runs (217 total proxy rows at readback), and all
206 selected OpenShell records (210 total proxy rows). These are separate
isolated CFN instances; controller/gateway technical recovery storage is retained.

Live testing found and corrected the deleted Go identity build target, stale
identity-revision readiness, OpenShell process release before MCP startup readiness,
same-ID re-enrollment from an empty retired receipt, and stale audit diagnosis.
Every native policy is qualified before processes are released; MCP control
dependencies must become ready before their callers. Audit reachability is
`Unknown` where the controller performs no health probe. No lease, timeout,
TLS/JWT requirement or containment check was relaxed.

Failed attempts and retries remain in the local evidence. Disk-full interrupted the
new CF startup; deleting only this campaign's unused image-import archives recovered
about 7.9 GiB, and the same CF secrets/volumes recovered without data deletion or a
global Docker settings change. An earlier loaded run saw ClickHouse killed by a
VM-wide OOM; the serialized retry passed. Legacy private CF images are AMD64 under
emulation; the native application/operator artifacts are ARM64. These runs do not
establish production SLOs, direct TLS interception or held-allow/stale-lease coverage.

Evidence is retained locally under the ignored directory
`integration-results/noa-minikube-47d6fca-20261112/`: `campaign.json`,
`openshell-campaign.json`, both audit-retention files, transition proofs and `REPORT.md`.
Source validation passed `make build`, all Go tests, 616 Python tests (five skips),
`make docs-beads-check` and `git diff --check`. Independent source review found no
actionable issue; controller command-order CI coverage is an optional follow-up.
Earlier dated sections below remain historical evidence for their recorded revisions.

## CFN audit native campaigns (2026-11-05)

The campaign used PR commit `44a7b3c`, rebuilt proxy images and pulled
CFN/management/Demo CE `latest`. Compose used a disposable copy with only
project/container/volume namespace overrides and the existing
`OXP_CLICKHOUSE_CONTAINER` verification input. The latest NOA SDK uses specialist
display names in its spans; the existing verifier was corrected to accept those
names while still requiring all completed specialists, LLM and MCP execution.
Minikube used profile `ioc-noa-cfn-372`, its own kubeconfig, Calico and the same
MAS across SHADi → Envoy transition. Existing profiles and data were preserved.

| Campaign | Measured result | Independent CFN readback |
|---|---|---|
| Compose Envoy | Passed full native verifier, content BLOCK/neutral, CFN/OXP outage recovery and five SDK cases | 41 selected records |
| Compose SHADi | Passed graph, content BLOCK/neutral, CFN/OXP/verifier outages and native MCP | 52 selected records |
| Minikube SHADi | Passed A2A ALLOW/BLOCK and CFN recovery; native MCP separately passed all three cases | 22 A2A-run records and 6 MCP-run records |
| Minikube Envoy | Accepted by Rafael. ABI, startup and ALLOW/BLOCK exercised; two automated attempts reached the 2-second CF timeout on the slow local machine | Independent persistence readback matched all 67 records in the Minikube profile, including SHADi and Envoy |

The two Envoy attempts retained the configured 2-second CF budget and refused the
upstream call when that budget expired. Rafael confirmed that the machine was slow
and classified these observations as local environment performance limitations.
They are not tracked as confirmed product defects. The observed load was about
6 CPU cores and 8 GiB; no timeout or assertion was relaxed, and original execution
logs are retained. Some binding snapshots reported `RuntimeAccessConflict` without
a detailed safe reason; no shared ServiceAccount or ownership mismatch was found.

`goak.24` is closed on Rafael's explicit confirmation of validation. The automated
timeout observations remain in the evidence as environment limitations.
Production CFN/CE release and TLS/profile qualification remain under `hck.1`/`vpf.2`.
The isolated Minikube profile was stopped, then removed after private PVC and etcd
backups were verified, to recover Docker disk space. Evidence and backups remain
local. Docker build cache was reclaimed after a disk-full interruption; no pre-existing
profiles or data volumes were removed. Calico was allowed to become ready before admission continued.

Evidence is preserved locally under the ignored
`integration-results/native-cfn-20261105/` directory. The measured run IDs include:

- Compose Envoy: `noa-cfn-audit-705ee20a920a4fbe958cd0eb34acb239`.
- Compose SHADi: `noa-cfn-audit-d9d2b7ee2cef492691e851fbc36fe9c5`.
- Minikube SHADi: `noa-mini-kube-shadi-53c16bd3e279437bb060b6dd8c9165b3` and `noa-mini-kube-shadi-mcp-483b4844931843f1800a5dec08c6b9eb`.
- Minikube Envoy environment-timeout observations: `noa-mini-kube-10f2cd7b019d4ca28ac1d8a48f1f2cc5` and `noa-mini-kube-077b10f39bae4c6196cce4aa8745e528`.

Review of the demo reader then added exact metadata-map comparison and bounded
pagination that stops once selected records are found. Regression coverage uses
existing test files, including 10,001 historical CFN records and deadline expiry.
These reader corrections are verified separately from the dated native runs above.

## Envoy renewal regression and CI follow-up (2026-11-05)

Follow-up on PR #370 retained the same isolated profile, canonical MAS/member
IDs and all four PVC UIDs. The complete Python suite exposed four stale-name
subcases in the MCP guard tests; selecting Deployments by their logical Pod role
fixed those checks. Python 3.12 completed 491 tests with four skips. The complete
Go suite passed with Go 1.25.9, as did race tests for operator and runtimegate.

The intermittent Envoy failure was reproduced in the second baseline run:
`noa-mini-kube-c6dbe663bb25487b9d7ab5642a8aa5ac`. The moderator's revision 52 grant
expired at `10:37:12.172875Z`; a request at `10:37:12.649Z` was correctly rejected
with `local_validation` and no upstream execution. Revision 53 was observed only
afterward. Repeated native proxy admin probes across the transitive participant
graph delayed renewal past the original canonical observation's 30-second bound.

The controller now reuses successful native observations within one reconciliation
only, for the exact Pod UID/version, protected profile UID/version and immutable
release. It reads the protected profile before reuse, checks cancellation and the
original observation deadline, and observes again in the next reconciliation.
Authoritative topology, identity, endpoint and credential validation still runs;
lease duration, expiry and revocation semantics are unchanged. Regressions cover
changed/missing profiles, Pod/release changes, canceled/expired observations and
probe counts across real reconciliation cycles. Independent review found no
remaining actionable issues after adding the protected profile dependency.

Two consecutive complete runs with the fixed operator passed ALLOW, BLOCK, three
MCP probes, CF-outage (`cf_timeout`, zero protected execution), recovery and audit
queue checks. Evidence: `noa-mini-kube-ff7e03ebda5c40eea22cce2e398babe8` and
`noa-mini-kube-6b1a5e9e820248c093c1c2daf00be612`. Post-admission sampling observed
no expired grants; the smallest remaining lease margin was 17.8 seconds. These
measurements cover the recorded demo workload and observation window.
The exact operator digest and grant observations are retained under
`integration-results/pr370-envoy-followup/`. This follow-up does not add a live
adversarial-bypass or held-allow/stale-lease qualification claim.

## Compose naming and native functional checks (2026-11-04)

Base source: `afb06057d42c74c9e38aaef8bcc6436e592ec9c9`, with the local Compose-name
alignment. The isolated profile `ioc-noa-main-afb0605` used Kubernetes 1.35.1,
Calico, Istio 1.30.2 for Envoy, eight reserved CPUs and 10 GiB. The global
`kubectl` context remained `docker-desktop`; the Compose stack was paused while
its containers and volumes were retained.

Physical NOA names now follow `ioc-scale-demo-noa-*`, shared enforcement names
follow `ioc-scale-demo-noa-enforcement-*`, and OXP follows the CF Compose
`ioc-scale-oxp-*` names. The generic deployment chart uses
`ioc-enforcement-proxy-*` by default. Prefix selectors, logical Service aliases
and resource replacement requirements are documented in the run guides.

The old protected generation was retired through the production transition
helper: revoke admission, observe zero old Pods, delete exact owned Deployments
and let finalizers clean retired bindings. A new explicit owner artifact changed
only workload refs, retaining the MAS and all agent/MCP/provider IDs. The original
provisioning receipt/artifacts were retained. Old database writers were stopped
before replacing their Deployments; PVC UIDs and credential references were kept.

Validation:

- Native Python suite: 167 cases, passing with two opt-in live cases skipped.
  Deployment/Helm/tooling suite: 50 passing cases. Helm lint, Python compilation,
  shell syntax and documentation consistency checks passed.
- SHADi: real ALLOW, BLOCK and CF-unavailable cases passed after migration, followed
  by three independent native MCP probes: neutral arguments allowed, credential
  export blocked and personal-data arguments blocked. The evidence checks exact
  canonical IDs and destination execution effects. LLM traffic is unmediated;
  native SHADi MCP remains experimental.
- The first run after the OXP restart failed the allowed-flow assertion because CF
  timed out on the concierge delegation. The destination counter did not advance.
  The warm repeat passed; the failing evidence was retained and no deadlines were
  relaxed. This is functional evidence, not a reliability or load qualification.
- Envoy's exact-artifact ABI phase passed; the earlier native flow passed ALLOW,
  BLOCK and the three MCP probes. Full verification did not pass: the CF-outage
  assertion saw local validation rejection, and a repeat rejected a CF ALLOW when
  activation became invalid before forwarding. No protected upstream execution
  was observed for those rejected requests. Availability investigation was recorded as Bead `qljy`; the dated follow-up
  above reproduces and addresses it. This historical run was not complete Envoy
  requalification.
  Opaque HTTPS model traffic and UI ingress remain unmediated.

The host-local evidence summary is
`integration-results/main-minikube-afb0605/qualification-summary.json`, with the
individual native, MCP, failed-run and resource-identity records referenced there.
Runtime evidence and the protected local environment are not release inputs.
This run does not add a live held-allow/stale-lease or adversarial bypass claim.

## Migration packaging checks (2026-11-03)

The native demo now owns its application wrappers and tests, UI and lockfile,
management provisioning client, identity loader, verification modules, environment
and Helm assets. It consumes reusable backend/operator build tools and published
application/SDK/CE dependencies. It has no cross-demo file imports or symlinks.

`test_setup.py` passed all five ownership checks, including rendering both adapters
in an isolated temporary repository with no Docker demo directory. Native Helm
lint and Python compilation passed. The independently owned UI passed clean
lockfile installation, ESLint, 15 Vitest tests, TypeScript compilation and the
Vite production build. These offline checks establish packaging and input ownership; they do not establish a new live Minikube acceptance run.

## Qualification status

Updated 2026-10-29.

### Second review: Helm upgrade and ownership regressions (2026-10-28)

These checks use the local fixes following `f01741c`. Installation now resolves
one values snapshot, checks ownership across the complete rendered release and
delegates update validation/three-way merging to Helm. It no longer submits a
second, JSON-merge interpretation of the workload to the API.

- `pr347-second-review-20261028/helm-api-red.log` reproduces the previous failure
  against the real API: a rendered Deployment with operator-added init container
  and volume is rejected by the old preflight because its candidate loses the
  volume. No live volume is deleted by that dry-run failure.
- `pr347-second-review-20261028/helm-api-green.log` passes both real regressions:
  installation plus two subsequent Helm upgrades preserve operator-owned volumes,
  init containers, mounts and annotations, including a literal-env-to-Secret-ref
  update; an unmarked ConfigMap name collision is rejected with the live resource
  unchanged. These tests use isolated namespaces and zero workload replicas.
- `pr347-second-review-20261028/python-summary.json` records the complete Python
  suite; the opt-in Helm/API tests above execute separately. The full backend
  suite is recorded in `pr347-second-review-20261028/go-final.log`.
- `pr347-second-review-20261028/operator-api-attribution-fixed.log` passes the
  moved opt-in controller lifecycle test with the production manager defaults.
  Related Deployment/profile positive controls exposed indexed unstructured Lists
  bypassing the manager cache; watch mapping now reads those indexes explicitly
  through that cache. The test also checks unrelated Pod/Secret/Deployment mapping,
  drift repair, bundle reload, RBAC and partial-rollout refusal. It attributes each
  mapping directly rather than guessing its origin from later reconcile visits.
  Preliminary mesh-startup and attribution failures remain in the same directory;
  the global-cache diagnostic run is not production-parity evidence.

This pass tests deployment semantics and operator diagnostics. It does not repeat
the CF/OXP application E2E runs below or qualify OXP semantic analysis.

### Review-fix requalification (2026-10-28)

These earlier checks used the first review fixes after `86460b8`, with local
enforcement artifacts and the existing published NOA/CF/OXP dependencies.

- `noa-mini-kube-0131a90e6c48474283a19189a60093af/evidence.json` passes the
  public Envoy verification: 26 governed ALLOW decisions, content BLOCK,
  MCP and LLM positive/negative SDK cases, and request-correlated CF outage
  with restoration. Synchronous application receipts identify the process and
  count real execution attempts; negative cases do not depend on absent spans.
- `noa-mini-kube-shadi-9217a1346d9e429f8aea0638851133e5/evidence.json`
  passes public SHADi A2A ALLOW, protected delegation BLOCK and CF outage with
  exact proposal/send references and unchanged execution receipts. The real
  Envoy-to-SHADi transition drained the existing bindings before deployment.
  Its first preflight exposed incompatible client-apply env merging; existing
  objects now receive server dry-run merge validation, without claiming fields.
  `pr347-review-fixes-20261028/preflight-dry-run-smoke.json` verifies env-list
  replacement, retained PVC defaults and absence of persisted dry-run changes.
- `pr347-review-fixes-20261028/wasm-hot-reload.json` records a same-name release
  ConfigMap update and workload artifact rollout without restarting the operator.
  A preliminary run exposed a stale Wasm image and failed with zero specialist
  executions. After rebuilding the current Wasm, the full verification above
  passed. Qualification now also requires accepted Wasm configuration and active
  runtime signals, because the ECDS dump alone can outlive a loading failure.
  `pr347-review-fixes-20261028/operator-runtime-rollout.json` records all three
  proxies ready under the rebuilt operator, with unchanged application templates
  and bundle, and matching active VM/plugin/configuration/journal metrics.
- `pr347-review-fixes-20261028/audit-db-probe.json` records PostgreSQL stopped
  for 70 seconds: audit history failed, while `/v1/settings` remained HTTP 200,
  the mediation Pod UID and restart count stayed unchanged, and a changed
  in-memory audit mode survived. PostgreSQL and the original mode were restored.
- `pr347-review-fixes-20261028/operator-live.log` passes the opt-in operator
  lifecycle test with a real API, manager/cache, watches and chart ServiceAccount
  RBAC: API defaulting, empty ConfigMap recovery, mutable release rollout,
  unrelated event isolation and rejection of an incomplete desired rollout.
  The secure journal fixture separately exercises real TLS and credential
  rotation; it does not qualify a deployed secure Pod/journal lifecycle.
- The Helm-owned PostgreSQL, ClickHouse and RabbitMQ initialization Jobs
  completed during real startup. `pr347-review-fixes-20261028/init-job-api-smoke.json`
  separately checks failed-Job retry ownership and UID/resource-version
  preconditions against the real API, using suspended Jobs and artificial status.
  That smoke test creates no Pods and does not establish database recovery.
- Compose Envoy public verification also passes with the new receipts:
  `noa/noa-clean-086cab7c-aa0d-40ad-b46d-7c51140f31a3` (full application flow,
  270 native spans), `noa/noa-enforcement-3c08046b-e156-4937-85b0-8c13c36f5a40`
  (content BLOCK, neutral execution, correlated CF/OXP outages and restoration)
  and `noa/noa-sdk-events-51d2d687-089d-4ece-a0a0-b01220ae03b7` (five MCP/LLM
  positive/negative cases) each contain a passing `evidence.json`.
- Compose SHADi public verification passes with the rebuilt runtime:
  `noa/noa-clean-1161026f-47e0-4f6d-a5b6-730f1ab493df` (73 native spans and
  seven linked route pairs), `noa/noa-enforcement-e90279b5-7e2c-4c1e-9990-9aaae4c63dfd`
  (content BLOCK, neutral execution and CF/OXP/verifier outages with restoration)
  and `noa/mcp-shadi-b9e30af5e76545fdb58e808dbf7e4a1e` (native MCP ALLOW and
  two content BLOCKs with destination evidence). A preliminary OXP-outage run
  stopped at ingress and returned no application session. The corrected verifier
  requires the exact input trace/span, classified authorization and linked host
  failure, with every application counter unchanged; it does not invent a session
  or accept a generic HTTP error. The preliminary failed evidence is retained.

OXP semantic analysis and production guarantees remain outside these checks.
The historical runs below retain their original scope and source revisions.

The earlier [full NOA requalification](#full-noa-requalification-2026-10-27) uses
enforcement source `fa8e0f6` plus the Compose gateway UID correction, real CF/OXP
and native NOA applications. Compose Envoy/SHADi and Minikube Envoy public
`action=verify` passed on 2026-10-27. Earlier Minikube SHADi A2A/MCP, lifecycle
and broker-recovery checks also passed within the scopes recorded below. Published enforcement-image acquisition is
excluded from this pass (`images=local`). Demo dependencies still include published
NOA/platform images; this is not a claim that every image was built locally.

Evidence under `integration-results/` is local and ignored, not checked-in fixtures.
Paths below name captured artifacts; inspect their contents and failed preliminary
attempts before citing results. This page owns the cross-infrastructure qualification
and remaining limits; the [Compose guide](../../../docker-compose/noa/README.md)
owns its commands and topology.

### Enforcement and operational evidence before the guard refresh

| Infrastructure / check | Verified evidence |
|---|---|
| Compose Envoy public verify | `demos-20261026/docker-envoy-verify-61313456.json`: exit 0, 221.68s. Native UI → moderator → all three specialists → MCP/LLM passed with 276 Observe spans; controlled content BLOCK, neutral ALLOW, CFN/OXP fail-closed outages and five SDK event cases passed. |
| Compose SHADi public verify | `demos-20261026/docker-shadi-verify-cc66a40b.json`: exit 0, 112.81s. Rebuilt current A2A release hosts and wrapper (`--pull`); first positive `noa/noa-clean-0696549e-e5fa-4cc0-a04d-83077e591065` executed all three specialists, with seven linked authorization/reply route pairs and 82 Observe spans. A2A content denial, neutral ALLOW, CFN/OXP/verifier outages and native MCP allow/two content denials passed. |
| Compose settings and existing-release lifecycle | `demos-20261026/compose-envoy-extra/evidence.json` and `demos-20261026/compose-shadi-extra/evidence.json` each passed 11 cases. Both backend and Explorer API GET/PATCH exercised all four audit modes. For `INTERNAL`, `NONE`, `CFN`, `INTERNAL_AND_CFN`, per-call internal record counts were respectively `1/0/0/1` (Envoy) and `2/0/0/2` (SHADi authorization plus observation). Existing MAS UUID, PostgreSQL container/volume identity and historical audit records survived public `up`, restart and manual attach. |
| Minikube Envoy public verify | `noa-mini-kube-cef5bc2d593148a282a872c8cdb1095f/evidence.json`: `passed: true`. First positive had 26 governed decisions and 262 spans. The first sensitive prompt produced model refusal (`passed: false`, retained); the controlled second prompt exercised a real BLOCK with three records. Five SDK cases and CFN fail-closed outage passed; three bindings were `Qualified`, with zero observed journal loss/failure/queue metrics. |
| Minikube Envoy settings and existing-release lifecycle | Combined evidence in `demos-20261026/mini-envoy-extra/evidence.json` and `mini-envoy-extra/resume-evidence.json` qualifies four-mode GET/PATCH (`1/0/0/1` internal records), public `up` boot `NONE`, PATCH `INTERNAL` then core-only restart back to `NONE`, and platform-only `bootstrap=no` followed by manual existing-MAS `register-ce`/association/`attach` and native MCP ALLOW. MAS/PVC/resource UIDs, release ownership, images and historical audit data were retained; final state was healthy `INTERNAL`. This was an interrupted and resumed qualification, as explained below. |
| Minikube Envoy additional OXP outage | `demos-20261026/mini-envoy-oxp-api-outage-6b6de909/assessment.json`: the same captured request returned HTTP 500 with `DEGRADED`, `posture=fail_closed trigger=cf_error` and upstream `NOT_CALLED`; all three native execution counts stayed `1/1/1`, and OXP was restored. The original harness incorrectly required content-policy BLOCK and remains failed. The corrected assessment sent zero additional requests. |
| Minikube SHADi public verify | `noa-mini-kube-shadi-150674ecff844251af9b4ad87b4065d4/evidence.json`: `passed: true`; public command exit 0 in 67.47s. The first positive incremented moderator and all three specialist counters from zero to one, with ALLOW authorizations and successful linked replies on all four A2A routes. Controlled schedule BLOCK left its execution count unchanged; CFN outage left all four counts unchanged and CFN was restored. |
| Minikube SHADi native MCP | `pr347-shadi-acdab0ebfcdb4b24bdd14171bf7f61d6/evidence.json`: `passed: true`. Native MCP neutral ALLOW, two content BLOCKs, linked observations and independent destination checks passed (`noa/mcp-shadi-88dc4ce9071b496f8fbca820f0aa50a2`). CFN outage refused the call with a degraded linked `NOT_CALLED` observation; recovery executed one allowed tool call. A direct HTTP MCP control still succeeded while CFN was down: this does not establish non-bypassability. |
| Minikube SHADi OXP and verifier outages | `demos-20261026/mini-shadi-oxp-api-outage-555f43d8/assessment.json` qualifies the same captured OXP-outage request: HTTP 503, one `cf_error` authorization and linked `DEGRADED/NOT_CALLED`, unchanged four native execution counters, restored OXP. Its original marker assertion remains failed: A2A ingress authorization captured no body, so correlation uses the unique source/destination authorization in the exclusive UTC request window and exact verifier logs. No additional request was sent. `demos-20261026/mini-shadi-enforcement-shadi-verifier-outage-14e6898e/evidence.json` passed verifier outage with unchanged counters and restoration. A subsequent native MCP ALLOW in the settings suite verified functional recovery. |
| Minikube SHADi settings and lifecycle | `demos-20261026/mini-shadi-extra/evidence.json`: all 12 cases passed, including four-mode GET/PATCH (`2/0/0/2` internal rows), boot `NONE`, PATCH `INTERNAL` then core-only restart restoring `NONE`, historical reads, existing-release upgrade and platform-only/manual `register-ce`/association/`attach` with a real native MCP ALLOW. The MAS, four PVCs, resource/release ownership, images and history were retained; the final boot/active mode was `INTERNAL`. |
| Envoy → SHADi adapter switch | `demos-20261026/adapter-switch-envoy-shadi.json`: retained the Management MAS/agent identities, four PVC UID/PV pairs, core/operator release ownership and common immutable images. Authorized de-adoption removed the former CASA MAS and three bindings before SHADi attached. `demos-20261026/adapter-switch-old-history.json` also read the original Envoy audit record unchanged through the SHADi stack. |
| RabbitMQ restart and first subsequent flow | `pr347-broker-e3c05937e43148899675c48fc0445175/evidence.json` replaced the broker Pod and verified automatic restoration of `claris → new_session_in`. With no intervening native warm-up request, `noa-mini-kube-shadi-f60ec34fb1314fb6bb469da9ebaf3b48/evidence.json` passed: its first ALLOW incremented all four counters `0 → 1`; controlled BLOCK and CFN outage also passed. Public verification exited 0 in 54.43s. `demos-20261026/post-broker-mcp/evidence.json` then passed one native MCP ALLOW, exactly one destination invocation and its linked successful observation. This measures the new flow and binding recovery, not lossless queues or semantic-analysis recovery. |
| Disposable operator lifecycle | `demos-20261026/operator-lifecycle/evidence.json`: uninstall/reinstall retained CRD and binding UIDs; standalone `6ba8c84` → integrated chart upgrade in the same release/namespace retained ownership and eight resource UIDs. Controller readiness and RBAC passed. This used the existing operator binary and no istiod or governed traffic; it qualifies packaging and retention, not traffic migration. |

The native MCP host used its canonical Dockerfile debug build; the release-build
claim applies to the A2A SHADi hosts.

Compose settings changes were process-local: public `up` set boot `NONE`, PATCH
selected `INTERNAL`, and restarting the core restored boot `NONE` while historical
records remained readable. Both adapters were restored to boot/active `INTERNAL`.
`CFN` modes prove internal persistence selection only; CFN audit ingestion remains
unimplemented. Manual onboarding reused an existing MAS and CE association through
`register-ce`/Management API/`attach`; fresh MAS creation and Management UI clicks
were not exercised. The native helpers' discovery behavior does not establish
cold-start or retry-free first-call qualification.

The first Minikube Envoy extras artifact remains `passed: false`: seven cases
passed before an external DNS failure downloading `istiod-1.30.2.tgz` interrupted
public `up` (`demos-20261026/mini-kube-envoy-up-b3cd1285.log`). Its `finally`
restored healthy `INTERNAL`. The resume artifact reused the captured baseline,
completed platform-only/manual-attach checks and retained the same identities/data;
it records `passed: true`, `combined_qualification_passed: true` and
`restored_healthy_internal: true`. This supports the combined checks, not an
uninterrupted suite. Fresh MAS creation and Management UI clicks remain untested.

Minikube used the isolated `ioc-istio-qualification` profile at 8 CPUs/10 GiB after
memory pressure at 8 GiB. The initial node OOM snapshot was zero; that observation
does not cover later child containers. At 10:37 on 2026-10-27, kernel evidence in
`demos-20261026/neo4j-pod-oom.log` records a real Neo4j Java process cgroup OOM
at the former 512 MiB limit. The working-tree chart raises Neo4j to 1 GiB and was
applied live. A subsequent exit 137 at 1 GiB coincided with `SandboxChanged`;
that exit alone does not establish another OOM.

Captured `minikube start` logs show containerd, Docker and control-plane restarts
(`demos-20261026/minikube-start-runtime-restarts.log`). The working-tree launcher
now checks Host/Kubelet/APIServer `Running` and Kubeconfig `Configured`, reusing a
healthy profile instead of issuing `start`; other states still start it. The regression
test failed against the previous unconditional start; the corrected full suite passed
360 tests with one skip. `demos-20261026/healthy-profile-reuse.json` also passed:
the API-server UID, container and restart count stayed unchanged, no `minikube start`
ran and no native application request was sent. The first SHADi deployment still used
the earlier startup path; its subsequent lifecycle runs exercise this correction.

Current binaries are from `f47395f5`, with an uncommitted chart correction that
removes the duplicated `/healthz` from the registered CE base URL.
`demos-20261026/ce-health-live.json` records the former 404/unhealthy registration
and corrected `healthy: true`, `status: online` result. The runtime evidence therefore
includes working-tree chart corrections; it is not qualification of unmodified HEAD.

`demos-20261026/final-state.json` records the final running SHADi demo: all 36
active deployments and 36 running pods were Ready, all four PVCs remained Bound,
backend/Explorer Settings and the demo UI returned HTTP 200, and boot/active audit
mode was `INTERNAL`. The API-server container/restart count stayed unchanged across
the corrected lifecycle runs, and the user's active context remained `docker-desktop`.
Readiness of the analysis workers is not semantic qualification. Compose was stopped
with its containers and volumes retained while this Minikube stack ran.

### OXP analysis evidence and limits

The 2026-10-22 embedding 403 is historical. Current provider preflight returned
HTTP 200; more strongly, actual OXP worker calls returned 200 and persisted 78
`azure/text-embedding-3-small` vectors of 1536 dimensions across eight sessions.
Native `session.end` arrived automatically after roughly five minutes idle; no
closure event was injected. All eight sessions normalized, and native Duration/Cost
metrics persisted. Evidence is `demos-20261026/embedding-preflight.json`,
`demos-20261026/oxp-analysis/summary.json` and
`demos-20261026/oxp-analysis/contract-and-graph-evidence.json`.

Full semantic analysis is still **not qualified**:

- The packaged MAS lookup aliases `masName`, but its DAL reader reads `masId`;
  decision-block dropped all eight sessions despite existing MAS/`executesSession` data.
- Session nodes lack `hasInitialState`/`hasFinalState` links required by input/output
  embedding and grouping queries. Persisted State embeddings alone do not satisfy that contract.
- Eight sessions are below hierarchical grouping's minimum of 20. No completed
  SemanticGroup attachment or routed semantic analysis/stateful evaluation was observed.
- The clean session persisted 11 LLMCall nodes, but the cost worker counted zero
  LLM calls and stored Cost 0. Metric persistence does not prove cost correctness.
- Trajectory is an unimplemented HTTP 200 placeholder; the execution-graph API
  synthesized a Session with null input/output and zero edges despite persisted graph
  nodes. Successful HTTP responses and worker readiness do not prove semantic results.

### Independent HTTP trace continuity

`demos-20261026/trace-correlation/summary.json` records a separate controlled CF
contract fixture with real Istio/Go/Wasm, a counted upstream and the INTERNAL journal.
The fixed-header control preserved its trace ID. The no-header case **failed**
trace continuity: Wasm's injected counter increased `0 → 1`, but filter/audit trace
`b16938f264d34778b17bb8a243459887` differed from upstream trace
`29c0734ce1a6ef81d0117faab37bfbee`. Each request had one exact marked audit record
and independent CF/upstream counter increments of one.

`demos-20261026/trace-correlation/diagnosis.json` records the pinned Envoy source
diagnosis: HCM creates its active span before decode
filters; Wasm derives a separate ID from `x-request-id`, which Go/audit uses, then
the router injects HCM's active span into the outgoing header. No configuration or
runtime fix was qualified in that capture. The correction and requalification
below supersede this gap. This result is separate from passing NOA routes that
carry native application-owned Observe activity context.

### Earlier qualification (2026-10-22)

The Compose-aligned demo passed live enforcement checks on 2026-10-22 against
real CF/OXP and native applications in profile `ioc-istio-qualification`:

- Envoy: `noa-mini-kube-0c256b8fd6914c53a5599d3d5afaeb80` passed ALLOW
  (26 governed decisions), controlled A2A BLOCK, five native SDK MCP/LLM
  allow/block cases and fail-closed CFN outage. Three current bindings were
  `Qualified`; observed journal loss/failure/queue metrics were zero.
- SHADi A2A: `noa-mini-kube-shadi-7134474a55bc47b69b8d75644483bef3` passed
  four-route ALLOW, sensitive schedule BLOCK and fail-closed CFN outage, with
  independent execution counters and linked response evidence.
- Native SHADi MCP: `noa/mcp-shadi-228143b0c77b44e7ac4f70693789c276` passed
  one neutral ALLOW and two sensitive BLOCK cases, three linked observations
  and exactly one destination tool invocation. This reused the Compose MCP
  verifier with Kubernetes exec/log/audit I/O adapters; the public Minikube
  `verify` command does not yet include this separate MCP check.

Evidence paths below are relative to `integration-results/` and remain local,
not checked-in fixtures. The Envoy run retains an unsuccessful preliminary BLOCK
attempt where the model declined delegation; the subsequent controlled delegation
provides the actual policy proof. A model refusal is not counted as enforcement.

The full stack, including eight OXP analysis workers, was enabled. Docker limits
for this profile were increased to 8 CPUs and 10 GiB after pressure at 6 CPUs/8 GiB.
This qualifies the measured enforcement flows, not semantic analysis correctness.
The first SHADi runs used published hosts from source revision `c9d9044`.
The follow-up below rebuilt both hosts from PR source `2942b9d`, including main's
bounded observation-error logs, and rebuilt the MAS wrapper with `--pull`.
Selected immutable digests are in the demo image ConfigMap and operator release bundle.

### Rebuilt-host and extended checks (2026-10-22)

- `noa-mini-kube-shadi-a6f2a668280f4553bee42902c8e98140` passed A2A
  allow/block/outage with rebuilt hosts and wrapper. The A2A host used the
  Dockerfile's `CARGO_PROFILE=dev` qualification profile, not a release build.
- A final repetition after broker restart,
  `noa-mini-kube-shadi-e96eeb5fa4d64b5d87de461f832cdb6d`, **failed** its ALLOW
  assertion: the concierge counter did not increase. Its authorization was
  explicitly blocked by CE check `OXP_SESSION_CONTEXT` (missing context), and
  the same trace recorded an OXP realtime-event read timeout. This is an open
  context-availability/repeatability limit, not a passing E2E run or a Rust
  transport failure. No policy or deadline was relaxed and no retry replaces it.
- `pr347-shadi-e0c1a761095b488f96d4bdbea599bda3` passed native MCP allow/block,
  CFN outage and recovery after a broker restart. During outage the application
  refused the call, the authorization retained the fail-closed CF-unreachable
  reason, its linked observation was `DEGRADED`/`NOT_CALLED`, and no native MCP
  destination invocation occurred. CFN was restored and a subsequent allowed
  native call executed exactly once. The separate native allow/block evidence is
  `noa/mcp-shadi-f59e7ac7a3c74b3685cfd7221771df0f`.
- The same run demonstrated a bypass limit: while CFN was down, a benign direct
  HTTP MCP call to `noa-mcp:8001/mcp` read `train_table.txt`. This unmediated path
  was reachable in that run. The guard refresh below closes this specific HTTP
  path; the demo does **not** provide universal non-bypassability.
- `pr347-broker-d16ccc2c10124dd08cc241355a547ac4` replaced the RabbitMQ Pod
  and verified automatic restoration of `claris → new_session_in`. Previously
  the ephemeral broker lost this binding while its old initialization Job stayed
  complete. The broker now declares the compatible exchange, queue and binding
  in a bounded `postStart` hook on every start, without waiting for workers.
- `pr347-oxp-77012242c6374479a165b9002143e7d3` records the analysis investigation.
  After restoring the binding, normalization processed the actual A2A session and
  wrote graph data. This does not establish semantic correctness: embeddings
  then returned HTTP 403 for `azure/text-embedding-3-small`, and the then-current key listed
  no authorized embedding model. That provider blocker is superseded by the current embedding evidence above;
  the remaining semantic limits are still explicit. API trajectory returned an unimplemented placeholder, and the
  sampled persisted-metrics read was empty; HTTP 200 is not analysis proof.

The extended MCP checks use the local Kubernetes I/O adapter described above;
they are not yet part of the public `verify` command. Failed preliminary harness
attempts remain alongside passing evidence, including corrections to pagination,
the authorization-versus-observation assertion and the HTTP control port.

The initial Cognition Store read exceeded the CE's 1s deadline; the earlier run
passed with the store warmed. No timeout was relaxed for the new runs either. The launcher handles existing
node limits and restarts CFN after first workspace binding. Cold-start availability
and the full OXP analysis pipeline require their own evidence.

## Correlation and MCP guard refresh (2026-10-27)

These checks use the working-tree fixes after `f47395f5`, not unmodified HEAD.
The operator now bridges HCM's active trace/span IDs into Go with native
formatters. Wasm preserves incoming carriers in this composition. Go strips the
internal headers and leaves absent wire context for the router to inject with
the tracer's actual flags; it does not guess sampling bits. Legacy explicit
bootstraps retain their existing default behavior.

- `fixes-20261027/trace-docker-qualification.json` records ten passing cases
  against the pinned real Istio Envoy and new Go/Wasm: missing header at 0%/100%
  sampling, existing sampled/unsampled carriers and tracestate, malformed/empty/
  duplicate rejection, spoofed internal headers and boundary parent linkage.
  The negative control passes only when it reproduces the expected missing-bridge
  failures. Actual upstream counters, CF references, exact-body audit rows,
  structured logs and decoded OTLP spans are captured independently.
- `fixes-20261027/trace-istio/summary.json` passes both requests through an
  operator-injected Istio workload. Each request called CF and upstream once
  and produced one exact-marker audit row. The missing-header trace ID now
  matches filter, journal and upstream. The SSH harness's CRLF parser failed
  after saving all traffic; offline Content-Length parsing assessed those same
  requests without sending another. Hash-authorized de-adoption removed only
  the fixture namespace/release and preserved the global CRD UID.
- `fixes-20261027/mcp-live-cb40f5fcb69e4ad8bcc6af55eef09297/evidence.json`
  passes real Minikube native MCP neutral ALLOW, two sensitive BLOCKs, CFN
  outage and recovery. Independent destination checks found only allowed
  execution. With CFN down, the receiver Pod IP's TCP/8001 timed out while
  its SLIM port remained reachable; the retired `noa-mcp` Service was absent.
- `fixes-20261027/guard-kernel-readback.json` records the real Pod's tc
  `mcp_ingress_guard` program, successful init termination, permitted loopback
  and repeated direct-port rejection with CFN available. The calling MAS
  process had zero effective, permitted and bounding capabilities. Isolated
  Docker controls additionally prove rejection with a deliberately wildcard-bound
  backend, denied unprivileged detach and persistence after application restart.
- `noa-mini-kube-shadi-c45ede60b2a54078aa0e506e4943d813/evidence.json`
  passes the public full NOA A2A verification after the guarded deployment:
  all specialists execute for ALLOW, the protected schedule call is blocked,
  and CFN outage leaves all four independent counters unchanged.
- `fixes-20261027/envoy-guard-live-authorized/sdk-summary.json` passes all five
  native SDK cases through an isolated real Minikube Envoy gateway: neutral
  MCP/LLM ALLOW and three content BLOCKs, using only explicitly authorized
  fictitious inputs. Independent backend spans show execution only for the
  allowed MCP call; denied calls have `NOT_CALLED` audit state. Direct backend
  TCP/8001 times out while the gateway remains reachable, the tc guard is attached
  on every external interface, and caller/backend capabilities are empty.
  An OTLP export timeout in the SDK caller remains a telemetry limit; audit and
  backend execution evidence do not establish complete distributed export.
- `ioc-runtime-guard-qualification-5eed82e14e/evidence.json` passes the optional
  standalone Compose guard with a CF contract fixture: ALLOW/BLOCK, fail-closed
  CF outage, direct-port denial, repeated startup, namespace-anchor restart,
  guarded-mode switch rejection and complete cleanup. Independent fixture
  execution counters back the decisions. This is not a real CF/OXP NOA Compose
  run. Both NOA Compose graphs render, and controlled lifecycle regressions cover
  partial startup cleanup, resetting the receiver/backend/initializer once, and
  rejecting cross-adapter `attach` before mutation; evidence is under
  `noa-compose-guard-lifecycle-20261027/`.

The first Envoy MCP request exposed FastMCP's HTTP 421 Host protection after moving
the backend to loopback. All six MCP routes now rewrite Host to `127.0.0.1:8001`,
matching that listener without weakening its protection. The same configuration
feeds Compose and Minikube; client mTLS and LLM authorities are unchanged. The
regression failed before the fix, then passed alongside the live SDK cases above.

Final local checks passed: all Go suites and build, 384 Python tests with one
Linux-only skip, both Helm adapter lints and 33 chart tests, six Rust tests and
Wasm build, frontend build and 15 NOA UI tests, actionlint and documentation
consistency. The skipped Linux credential-ownership test passed separately inside
Docker. The pinned Istio and standalone Envoy Go plugin ABI checks also passed.

The live rollout exposed an unrelated-prefix hardening bug: applying MAS
capability restrictions to the Nginx UI caused its cache `chown` to fail.
Hardening is now restricted to the actual MAS processes and trusted receiver;
the regression failed first, then passed, and the UI rollout recovered.

The Docker Desktop engine restarted during this qualification and its original
profile container disappeared. Recovery reused the retained etcd, certificates,
exact kubeadm/CNI configuration and four PVs; no datastore reset occurred.
Original OXP image aliases were restored to the exact retained bits, with no OXP
source/configuration changes or replacement images deployed. Kubelet briefly
pulled public Redis 7.4.12 and a same-version Neo4j 2026.10.1 image before their
original aliases were restored; those running instances were not downgraded.
CFN's database-startup failure was preserved, then only CFN was restarted after
the database became available. This recovery is not uninterrupted availability
or a qualification of those public-image changes.

The guard is a specific IPv4 TCP/8001 boundary, not a CF decision engine or a
general egress policy. See [its threat boundary](../../../../backend/bpf/mcp_ingress/README.md).
CI now builds and kernel-tests its image natively on AMD64/ARM64 and includes it
in the existing trusted main publication and immutable Helm release. It also
runs the real HCM positive/negative regression. Hosted CI and publication of this
working tree require a later authorized push; local checks do not establish them.
OXP semantic analysis remains unqualified and outside these changes at the
owner's request. The earlier semantic diagnosis remains evidence, not an OXP fix.

## Full NOA requalification (2026-10-27)

The public commands were exercised against the real CF/OXP stack with local
images after `fa8e0f6`, including the Compose gateway UID correction described
below. The command logs, image IDs, boundary probes and failed attempts are under
`integration-results/noa-complete-20261027/` (local, ignored).

- Compose/Envoy `action=verify` passed the full UI/moderator/three-specialist
  MCP/LLM flow with 270 native Observe spans
  (`noa/noa-clean-39983297-58db-4c4d-826d-8bf1b6879df6`), content denial and
  neutral control plus CFN/OXP outage/restoration
  (`noa/noa-enforcement-cede94ce-e692-4063-8310-ecaf7926799a`), and all five
  event-backed SDK cases (`noa/noa-sdk-events-402ab1d7-cd58-4f8e-8c8e-3b7ce7831367`).
- Compose/SHADi `action=verify` passed the full flow with 76 native spans and
  seven linked authorization/reply route pairs
  (`noa/noa-clean-4c5cf20c-ac21-4e9d-bcdd-311a77e4b0a7`), content denial,
  neutral control and CFN/OXP/verifier outage/restoration
  (`noa/noa-enforcement-c8d1f35d-afd8-4195-8b27-26488ab73b6d`), and native
  MCP ALLOW/BLOCK/BLOCK with independent destination evidence
  (`noa/mcp-shadi-34560b1b6f194ced8349f36fc9085aa3`).
- Minikube/Envoy `action=verify` passed
  (`noa-mini-kube-760c0a1ed72a4845b29c78c9fe910ed4`): 26 governed ALLOW
  decisions across the three specialists and MCP/LLM, controlled content BLOCK,
  all five native SDK cases and fail-closed CFN outage/restoration. Native
  Observe references/events and Audit Flows were checked; all three current
  bindings became `Qualified=True`, with zero journal loss/failure/queue metrics.
  The first sensitive wording was declined by the moderator; the second reached
  enforcement and was blocked without concierge execution. Both candidates
  remain recorded. A fresh post-recovery kernel probe passed direct-port denial,
  receiver/loopback reachability and zero caller/backend capabilities.

The initial Compose/Envoy startup failed because the image's root entrypoint
tried to `chown` stdout/stderr after capability removal. Envoy now runs as
`1000:1000`, the owner of its private TLS key; all capabilities remain dropped.
The regression failed before this correction and passed afterwards. The complete
Python suite then passed 385 tests with the existing Linux-only skip. Real guard
probes passed in both Compose adapters: direct backend TCP/8001 timed out, the
trusted receiver remained reachable, tc filters were attached on every external
interface and caller/backend capabilities were empty. Before controlled shutdown,
42 Compose containers were running and all configured healthchecks passed; named
volumes remain.

The first Minikube/Envoy run returned an application answer but failed qualification
when ClickHouse's liveness timeout caused a restart and killed the evidence query
with exit 137 (`noa-mini-kube-d15c4590b6a041b282ed7812fe15a7fd`). With explicit
owner approval, only ClickHouse resources/probes in this diagnostic profile changed:
CPU limit 2, probe timeout 5s and a bounded startup probe. Its image, memory limit,
environment, data and CE/CF decision budgets stayed unchanged.

Profile recovery required additional environment work. A normal resume disabled
the restored bridge CNI; the exact saved configuration was reactivated. The profile
container disappeared during the interruption while its persistent volume remained.
An offline etcd/certificate snapshot preceded reconstruction of the missing control
files; CA hashes and all four PVC identities were preserved. Sixteen GHCR aliases
and seven local artifacts were restored to their exact existing image IDs/digests.
The recreated node reused old 6 GiB/4 CPU limits despite the requested arguments,
causing OOM kills and a disconnected request
(`noa-mini-kube-fb08ff561526426fbf08e050a956f86b`). Its prior 10 GiB/8 CPU limits
were restored live, and all deployments became available before the next attempt.
These failures remain evidence; this recovery is not a cold-start availability claim.

## Secure journal lifecycle qualification (2026-10-29)

This isolated runtime run used main `3a36f0f` plus the local NOA journal/profile
and refresh changes, before PR #360 was merged. The change is now rebased onto
main `931aa7e`; the historical runtime artifacts do not represent a fresh run of
that combined bundle. The cluster is
`ioc-noa-01a1872c`, Kubernetes `v1.35.1` on ARM64 with Calico and pinned Istio
`1.30.2`. Current-main Linux Go artifacts passed both Istio and standalone Envoy
ABI preflights; those preflights use protocol fixtures. The subsequent NOA
checks use actual CFN, Demo CE, OXP, Collector and published native NOA processes.
Exact running image IDs and node versions are in
`integration-results/noa-secure-01a1872c/runtime-versions.json`.

The journal uses a session-owned disposable PKI. The CA signing key remains on
the host; each Kubernetes journal Secret contains only `ca.crt`, `tls.crt` and
`tls.key`. The server and four writers have separate Secret references. Native
application containers do not mount journal credentials. Public certificate
fingerprints and Secret/Pod metadata are retained without credential values.
TLS probes use fresh loopback tunnels per case and require an explicit TLS error
for negative transport cases, excluding a dead tunnel as a false-positive result.

| Runtime check | Observed result |
|---|---|
| Real NOA baseline | ALLOW persisted 26 unique final records; each specialist executed once. Controlled A2A BLOCK retained three records and did not execute the target. CFN outage retained one classified fail-closed record and did not execute protected specialists; CFN was restored. The first block prompt was declined by the model and remains a failed preliminary case. |
| Native SDK evidence | MCP ALLOW/BLOCK/BLOCK and LLM ALLOW/BLOCK passed with exact pre-call event references. Native Observe and HTTP carrier ownership were retained; no sampling flags or replacement carriers were fabricated. |
| Writer authorization | The authorized writer reached record validation; a trusted but unlisted URI SAN received PermissionDenied. Wrong server SAN and missing client certificate failed at TLS. Empty diagnostic appends wrote no synthetic records. |
| Writer leaf/Secret rotation | Updating the schedule writer Secret changed its binding hash and replaced its Pod. The projected public certificate hash matched the new leaf. A native ALLOW then persisted 26 records. Gateway leaf rotation plus explicit rollout also delivered five controlled native records. |
| Journal server rotation | After explicit journal restart, fresh connections observed the new server certificate fingerprint. All authorization controls still passed, and a native ALLOW persisted 26 records. The CA stayed unchanged; old-leaf revocation and CA rollover were not qualified. |
| Application restart | Only the concierge application container restarted. Pod UID and proxy restart count stayed unchanged; the application receipt instance changed. Subsequent native execution and delivery succeeded. |
| Bounded normal outage | With capacity 256, the full NOA request completed while the journal was stopped. All four writers recorded delivery failures without drops; all three bindings became unqualified. After recovery, 26 unique native records persisted, queues emptied and all bindings qualified again. |
| Deliberate saturation | With gateway capacity 2 and journal unavailable, eight native MCP tool calls completed and generated 26 final-record IDs. There were 23 observed overflow drops, two queued records and one in-flight record. Recovery persisted exactly the three retained IDs, with no duplicates or late additions during quiescence. |
| Rollout with pending records | Three native tool calls generated 11 records: eight overflow drops and three pending records. Replacing the gateway Pod lost those three volatile records; old IDs remained absent and metrics reset with the process. New native calls then persisted five records. This is expected bounded-best-effort loss, not a durability guarantee. |
| Shared deployment chart | In `ioc-noa-deployment-01a1872c`, the actual chart ran the journal as UID/GID 65532, without an API token, DB or UI. Switching `journal.serverSecret` to a versioned Secret replaced the Pod and served the new certificate. The dereferenced key projection was `0440`. Proxy replicas were zero and audit mode was NONE, so this checks server TLS/lifecycle only. |

The final successful evidence files are `rotation-evidence.json`,
`queue-lifecycle-evidence.json`, `full-outage-and-app-restart.json` and
`shared-chart-journal.json` under `integration-results/noa-secure-01a1872c/`.
The baseline real NOA evidence is
`integration-results/noa-mini-kube-8d595f2893134c3a84b4a2e9a5b28e78/evidence.json`.
Queue stress temporarily enabled an Envoy admin listener on Pod loopback only;
it had no Service and was removed afterward. Journal replicas, gateway capacity
256 and the original bootstrap were restored.

Preliminary setup/driver failures remain in the same directory. In particular,
`refresh` originally restored host-local tags for init-only images; the fix
retains the deployed immutable image catalogue, with a regression for helpers
and multiple workloads sharing one image key. A driver stdin error and a
permission check of the projection symlink rather than its target were corrected;
their failed attempts were retained. The shared chart's explicit UID originally
left its primary GID at zero, with credential access through supplemental
`fsGroup=65532`. The runtime templates now also set `runAsGroup=65532`; the final
chart check repeats versioned-Secret rotation and TLS controls with both UID and
primary GID 65532. Historical pre-fix evidence is retained separately. Preliminary
failures are not successful qualification cases.

This is local development qualification with real services and a secure journal.
That earlier run used CF plaintext and the historical development A2A binding
exception. It excluded the protected identity/approval path subsequently merged
through PR #360; the combined profile is qualified separately below. No production
PKI, production CE semantics, native AMD64 full-demo acceptance, universal bypass
resistance, crash durability, full CF tracing or CFN audit ingestion is claimed.
Internal PostgreSQL/Explorer remain local debug facilities.

## Combined protected NOA and journal qualification (2026-10-29)

PR #361 combines `NOA_K8S_PROTECTED_LOCAL=true` and
`NOA_K8S_JOURNAL_TLS=true` on an isolated Calico/Istio-CNI profile. The runtime
uses the current Go plugin, operator and journal with actual NOA, CFN, Demo CE
and OXP. It reuses the protected identity implementation from PR #360 and adds
native-cluster selection for the moderator's repeated A2A paths. Caller service
addresses and native SDK publication remain unchanged.

The moderator has a dedicated ServiceAccount and approved Pod UID/IP/hash;
its outbound rules use `istio_local_workload`. Specialist inbound gates require
the exact moderator mesh SAN under STRICT mTLS. The active outbound clusters
carry each specialist's exact SAN. Calico denied a separate, unmeshed probe to
all three specialist Pod IPs. Applications drop capabilities and do not mount
proxy identity/journal volumes or API tokens.

| Check | Observed result |
|---|---|
| No local grants | A real native delegation was rejected by the local identity gate; all three specialist execution receipts stayed unchanged. |
| Integrated native flow | `noa-mini-kube-5edd23d9a4d74a188d5d750aa2e2675e/evidence.json` passed 33 ALLOW records, three BLOCK records, classified CF failure with no specialist execution, MCP ALLOW/BLOCK/BLOCK and model ALLOW/BLOCK. All records reference native spans/pre-call SDK events; all four bindings qualified. |
| Moderator credential rotation | Drain/revoke preceded the same-name client Secret update. The replacement had a new Pod UID and configuration hash, mounted the new certificate fingerprint and received a fresh individual grant. The old UID was absent. The integrated flow above used the replacement. |
| Server leaf rotation | An explicit journal restart served the new DER fingerprint. Authorized-writer, unauthorized-SAN, wrong-server-SAN and missing-certificate controls passed again. The CA was unchanged; no revocation/CA-rollover claim is made. |
| Application-only restart | The moderator app instance and container restart count changed, while Pod UID, hash, proxy restart count and mounted grant stayed unchanged. The subsequent native flow completed. |
| Combined journal outage | With capacity 256, all five writers observed delivery failures without new drops, while a real three-specialist flow completed. All four bindings became unqualified. Recovery persisted 35 unique records, emptied all queues and requalified all four bindings. The temporary loopback-only gateway admin was removed and the gateway restarted. |

The combined artifacts are under `integration-results/noa-protected-01a1872c/`:
`network-isolation.json`, `no-grants.json`, `combined-rotation.json`,
`app-only-restart.json`, `combined-journal-outage.json` and
`tls-authorization.json`. They are local ignored qualification evidence, not
published credentials. The earlier saturation/volatile-loss cases above remain
separate historical journal evidence; best-effort queues have no crash-durability
or zero-loss guarantee.

Failed attempts remain available: the first integrated driver still expected
three bindings; a later nominal flow lost causal OXP context during synchronous
ClickHouse publication and the Demo CE correctly denied it. Docker cache cleanup
recovered disk space. Measured ClickHouse CPU throttling motivated the protected
profile's four-CPU burst limit; the successful combined run used that capacity.
Publication and decision deadlines, native SDKs and sampling carriers were not
relaxed or fabricated. These bounded passes do not establish cold-start or
long-running availability.

The UI-to-moderator HTTP hop remains a local development exception; protected
A2A delegation has no `allow_insecure_local` substitute. CF transport remains
explicit development plaintext. Production PKI/CE semantics, native AMD64
full-demo acceptance, universal bypass resistance, full tracing and CFN audit
ingestion remain outside this qualification. PostgreSQL/Explorer are local debug
facilities.

## Automatic adapter setup qualification (2026-11-04)

The native demo now uses one six-member canonical identity artifact for both
adapters: a thin `noa` caller, `noa-moderator`, three specialists and the MCP
server. Real CFN onboarding with bootstrap and attachment to an existing MAS
with an external YAML both passed. The protected operator reads the supplied
IDs and deployment configuration; it does not discover CFN membership.

The latest local qualification used the real CFN, demo CE, OXP and NOA
applications with analysis workers disabled:

- SHADi A2A ALLOW, sensitive BLOCK and CF outage passed in
  `noa-mini-kube-shadi-481394c59cfd4e199ac9e44cef17d0ee`; native MCP ALLOW
  and two BLOCK cases passed in `noa-mini-kube-shadi-mcp-5ea905cfc4de4af1992a2e9740a69ec0`.
- SHADi → Envoy preserved the external YAML bytes, MAS/member IDs, CE policy,
  protected source UID and PVC UIDs. The reverse transition drained old physical
  generations and qualified new Pods before completing.
- Envoy ALLOW/BLOCK, three MCP cases and fail-closed CF outage passed in
  `noa-mini-kube-8079416074e64776bcb72e81ec02c500`. The final replacement-MAS
  campaign `noa-mini-kube-64aac22f081d4265bf67e627b0924b29` passed 24 allowed
  decisions, one blocked decision, MCP ALLOW/two BLOCK cases and the CF outage.
- For each adapter, the developer deleted the exact existing MAS, confirmed no
  protected execution, created a replacement and published its explicit IDs in
  the same owner YAML and protected ConfigMap. All six actual workload
  environments, current grants and Envoy projections matched the replacement.
  Operator Pod UIDs/restart counters, native Deployment UIDs and the protected
  source UID stayed unchanged during each watcher cycle. Only the external CE
  was separately restarted to reload its policy. Evidence is under
  `noa-mini-kube-pr367/watcher-20261104/{shadi,envoy}/`.

CFN deletion alone is not an operator watch event. Existing disposition calls
fail closed until the developer publishes the replacement identity revision.
The YAML remains ignored at `.local/identities.test.yaml`; no registered IDs or
qualification fixtures were added to runtime implementation.

Live checks exposed and corrected SHADi private-socket UID ownership, caller
readiness through an unmediated HTTP route and the rollout wait budget. The
separate operator fix recovers a completed credential init whose acknowledgement
was lost: admission stays revoked while the exact UID/version-qualified Pod is
replaced and fresh installation receipts are required. A new independent
operation recovered after a stale SLIM connection failed; business dispatches
were not replayed. Failed qualification artifacts remain preserved.

The full native stack now automatically reserves 8 CPUs/10 GiB, with a 2 GiB
ClickHouse limit. Earlier 6 CPU/8 GiB runs hit memory pressure and Kubernetes API
timeouts; ClickHouse also rejected telemetry at its former 1 GiB limit. The
collector now has a bounded in-memory ClickHouse queue and retries transient
exports for up to 60 seconds. Its actual 0.121.0 binary validated this config.
A SHADi verifier false negative from delayed span export was corrected by
correlating the request trace directly with complete journal pages; linked
reply and independent execution checks remain mandatory. The public Envoy
verifier still requires its native span/event correlations.

A stopped Docker Desktop node resumed with the same data volumes. These checks
establish the scoped adapter/setup lifecycle above; analysis-worker semantics,
universal cold-start availability, native AMD64 qualification and durable trace
recovery across collector restarts remain outside this run.

## Envoy protected deployments qualification (2026-11-19)

The Envoy-only PR #396 passed the public NOA `action=verify` suite in both
Docker Compose and Kubernetes/Minikube with real configured CF/CE/OXP and model
services. SHADi provider mediation belongs to PR #397 and is outside this campaign.

| Required live evidence | Docker Compose | Minikube |
|---|---|---|
| UI, moderator and all three specialists, with MCP/model calls | PASS; 266 Observe spans | PASS; initial flow and both recovery flows |
| A2A content BLOCK and independent destination execution checks | PASS | PASS |
| MCP SDK neutral ALLOW and two content BLOCK cases | PASS | PASS |
| Model SDK neutral ALLOW and credential-export BLOCK | PASS | PASS |
| CFN unavailable, fail-closed and restored operation | PASS | PASS |
| OXP unavailable, request-correlated hold and restored operation | PASS | PASS |
| Independent persisted CFN audit readback | PASS | PASS |

Both public verifiers exited zero. Native final evidence is
`noa-mini-kube-2ac7555b836942faad8d78df2a092692`; all six physical bindings finished
`Active` and `Qualified=True`, with empty unsupported coverage. The routing-only
caller reports `mediated: 0, operationalOnly: true`. Native required application
cases passed; the verifier also preserves a preliminary moderator refusal that
does not count as a successful policy BLOCK. The subsequent controlled delegation
was blocked without executing the concierge.

Docker final evidence comprises `noa-clean-aeac4cf6-b1e2-4c0d-beeb-7cddfae7b976`,
`noa-enforcement-2c5ce7cf-0ba6-4254-99c8-9b023aa51ebf`,
`noa-sdk-events-8cfeef81-089c-4c40-a74d-11a9c9614a31` and
`noa-cfn-audit-81e2e28b20bb4a03bf42332356ba4467`. Detailed logs remain local under
`integration-results/pr396-envoy-green-20261119`; credentials and raw model data
are not committed. Earlier failed attempts are retained rather than relabelled.

The fixes exercised native provider TLS origination with exact SNI/SAN and CA
verification, active SDS roots, fresh TLS handshakes on destination-specific
inbound chains, and strictly bounded native RBAC before terminal BlackHole chains.
The actual moderator proxy's persistent Kubernetes API connections fell from 23
to one after sharing the activation poller across identical HCM configurations.
Reference closure, API-error revocation, the 30-second maximum lease and revision
anti-replay checks remain enforced. Real pinned-Istio ABI qualification passed.
Docker exercised authoritative Compose-file inheritance, preserved environment,
platform and readiness, and canonical physical-container recovery. Its operator
uses the packaged Docker 29.5.2 CLI/Compose 5.1.4 reference-preservation build gate.

This was an isolated local ARM64 laboratory with some published AMD64 application
images running through emulation. Both final runs used an explicit 10-second CF
decision budget; the product default was not changed. Native Kubernetes was 1.35.1
with containerd, Calico, administrator-selected CNI 1.0.0 and pinned Istio 1.30.2;
analysis workers remained enabled. Existing canonical identities were retained.
The updated demo model policy was applied through the existing owner attachment/
refresh paths, preserving original bootstrap receipts. Native and Docker stacks
were run separately to avoid resource contention.

These passes establish this local Envoy matrix. Integrated production qualification,
native AMD64 hardware, arbitrary CNIs/protocols and universal DLP remain separate.
The model demo rule recognizes contiguous 13–16-digit cards or fully grouped card
formats; arbitrary partial grouping is outside its scope. The bounded rule avoids
mistaking LangChain UUID metadata for a card without altering SDK events or IDs.

## Remaining demo qualification

The [local deployment run on 2026-10-26](../../../../deployments/README.md#local-deployment-validation-2026-10-26)
uses a CF contract fixture and remains separate from the real CF/OXP NOA evidence above.

| Check | Remaining evidence / limit |
|---|---|
| Public verification coverage | Envoy `verify` covers its declared A2A/MCP/model paths and CFN/OXP recovery, as qualified on 2026-11-19 above. SHADi `verify` covers its declared A2A/MCP paths. OpenShell `verify` adds selected HTTP/1.x model routes, independent receiver counts and opted-in outages; `mcp-verify` is narrower. The 2026-11-13 public campaigns above retain their exact evidence scope. |
| Further lifecycle variants | The dated campaigns record shared identities, bootstrap, external-YAML attachment and replacement-ID watcher cycles for all three adapters. The public OpenShell launcher also passed retirement/reattachment with retained platform state. Management UI form interactions and fresh standalone CE administration remain separate. |
| Activity correlation | Native Envoy span/event references and SHADi request-trace journal correlations passed with real execution receipts. The CFN tracing RPC and broader distributed-trace contract remain outside scope. |
| Broader availability | The current launcher provisions the qualified capacity and bounded collector retry defaults. Node/data recovery and complete adapter campaigns passed. Universal cold-start or long-running availability remains unqualified; earlier context races, telemetry loss and resource failures remain preserved evidence. |
| OXP semantics | Resolve/verify the packaged MAS lookup, Session IO links, grouping minimum/sample evidence, cost correctness and actual semantic outputs described above. Embedding authorization is no longer the blocker. |
| Native AMD64 full demo | Run real CF/OXP NOA on native AMD64 hardware. Captured CI at `f47395f5` has 33 successful and two skipped checks, including both architectures' image builds and Envoy ABI plus controlled integration suites; these do not establish a native AMD64 full NOA run. |

Disposable operator CRD retention and same-release packaging migration passed as
bounded above. Published enforcement-image acquisition remains outside this local-image
pass. Emulated amd64-only demo applications on ARM64 do not qualify native AMD64 runtime behavior.

## Preflight checks

```sh
make demo name=noa adapter=envoy infra=mini-kube action=config
make demo name=noa adapter=shadi infra=mini-kube action=config
make demo name=noa adapter=envoy infra=mini-kube action=doctor
```

Rendering does not apply manifests or expose credential values. Envoy startup checks
the current Linux plugin against the exact pinned Istio binary and gateway binary.
Automatic startup waits for current canonical identities, qualified physical
participants and unexpired operator grants, together with application readiness.
SHADi waits for its verifier, receivers and applications; it does not require
Istio. OpenShell additionally qualifies the actual native sandbox/supervisor
instances and keeps the five source Deployments stopped.

## Live acceptance checks

After startup, with the matching adapter:

```sh
make demo name=noa adapter=envoy infra=mini-kube action=verify
make demo name=noa adapter=shadi infra=mini-kube action=verify
# Requires the independent model receiver configured in the run guide:
NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true make demo name=noa adapter=openshell infra=mini-kube action=verify
# Focused MCP and CFN readback without model/outage checks:
make demo name=noa adapter=openshell infra=mini-kube action=mcp-verify
```

| Adapter | Required evidence |
|---|---|
| Envoy ALLOW | All three specialists execute; governed A2A, MCP and model decisions match native Observe trace/span references; MCP/model native pre-call events are present; real provider TLS origination must be qualified |
| Envoy BLOCK | Controlled specialist delegation is blocked without executing the target; real native SDK MCP and model clients independently exercise ALLOW/BLOCK policies |
| Envoy CFN outage | The first governed model/A2A/MCP boundary fails closed and no protected specialist executes; CFN is restored in `finally`, followed by a fresh fully governed ALLOW |
| Envoy OXP outage | An exact request marker and canonical audit identity prove BLOCK/DEGRADED with upstream NOT_CALLED while OXP is stopped; independent specialist counters stay unchanged; OXP is restored in `finally`, followed by a fresh fully governed ALLOW |
| SHADi ALLOW | Four sender routes have ALLOW authorizations and successful linked reply observations; independent moderator/specialist counters increase |
| SHADi BLOCK | Sensitive schedule delegation has a recorded BLOCK and the target counter does not increase |
| SHADi CFN outage | Ingress fails with the exact request's classified CF unavailable/timeout authorization and distinct trusted-host send reference; all independent execution counters remain unchanged; CFN is restored in `finally` |

The Envoy driver independently reads the selected run records from CFN and checks
current binding identities, generations, runtime gates and coverage. Supported
bindings require `Qualified=True`, `Active` and current physical grants. The full profile rejects
all unsupported coverage, including opaque HTTPS and identity-only members. The explicit routing-only
caller reports zero business routes with `operationalOnly: true`; UI ingress remains an operational
capability. Diagnostic coverage inspection can still describe older partial profiles, which cannot
pass this full campaign. These are current verifier requirements, not a new live pass claim.
Normal verification requires no increase in `ioc.audit_cfn_dropped_total` and
empty final queues (`ioc.audit_cfn_queue_depth=0`). Delivery failures during the
controlled CFN outage may increase; audit reachability does not gate activation.
Model refusal alone is not a successful policy test. Failed attempts retain evidence.

On outage, the native application's error response can omit `session_id`. The
driver then requires a unique request marker in the captured audit body, a
fail-closed CF degradation with upstream `NOT_CALLED`, and the exact native
trace/span in OXP. It reads the actual published session ID, rejecting ambiguous,
redacted or truncated evidence; it never derives a session ID from a trace ID.
CFN restoration runs in `finally`.

## A2A JSON response qualification

**SDK output transition — 2026-12-03:** this profile now defaults to
`A2A_RESPONSE_ENABLED=false`. The campaign below describes the legacy response
path; it does not qualify the new SDK `agent.output` path. Migrate the response
policies and qualify this profile with a compatible CE before enabling it. See
[configuration](configuration.md) and the
[review fixes](../../../../docs/validation/a2a-response-final-review.md#fixes--2026-12-03).

Run `make demo name=noa infra=mini-kube adapter=envoy action=response-verify`
after deploying the current native Envoy artifacts. The focused campaign runs
the real NOA HTTP A2A client in the moderator and verifies four outcomes: request
and response allowed; request blocked before specialist execution; response
blocked after specialist execution; and response allowed after policy restoration.
It compares independent specialist execution counters, client HTTP/body results,
and separate linked request/response audit records read from CFN. An admitted
native call has two request and two response observations: moderator outbound
and specialist inbound. Each response must link to its own request audit ID,
with unique response spans. An outbound request denial has exactly one request
record and no response record. This campaign requires both physical gates enabled.

The response-deny case temporarily adds a canonical pair-scoped JSON content
rule to `demo-configs` and restarts the existing CE. A `finally` block restores
the original policy, including on failed qualification. The evidence records
both declared and running CE image identities before and after; image changes
fail the campaign. This command leaves CFN/CE binaries and contracts unchanged.
Configuration/unit-test success does not establish live native qualification.
The response profile is bounded, uncompressed JSON; SSE, compression, trailers
and other unsupported response envelopes fail closed.

## Native response qualification — 2026-11-27

The isolated `ioc-noa-response-containerd` profile passed the four real NOA
request/response cases twice, including a repeat with the final operator and
node-guard images. Each allowed request had two physical request records and
two separately linked response records. Response BLOCK followed one specialist
execution and returned only the safe denial; request BLOCK caused no specialist
execution. The original policy and unchanged CE image were checked after each run.

The full native campaign also passed the three-specialist flow, five MCP/model
SDK cases, CFN and SCOPE fail-closed outages and fresh recovery calls. Independent
CFN readback verified 98 selected persisted audit records. One preliminary
LLM-sensitive prompt did not produce a delegation and was not counted as a gate
pass; the subsequent controlled delegation exercised the real denial.

Qualification initially refused all bindings because Istio generated
`proxy_100_continue=true`; 23 governed moderator HCMs retained that default despite
the false MERGE. Setting the demo-owned Istiod revision's
`ENABLE_100_CONTINUE_HEADERS=false` produced safe active dumps. The final six Pods
had 140 governed HCMs with forwarding disabled and six qualified bindings.
Request-only native deployments retain their previous HCM behavior; response
qualification uses the actual immutable proxy setting, not the operator's flag.

The profile uses Kubernetes 1.35.1, containerd 2.2.1, Istio 1.30.2 and Calico with
a verified `1.0.0` CNI chain. The old Docker/CRI profile was preserved: cri-dockerd
does not supply the Pod UID required by the guard. No identity or containment
check was relaxed. CFN and Demo CE remained the existing `2026-11-24-a5d8370`
images, with registry digests respectively
`0dcd0bd90a6ddd957406c019de5fdf5cba54cbe4de3a252b57dd99cf1b5cd19c` and
`2fa403cc069dbad0c262dafc4cbce2e8f54184a95b5f86b7943f2b1794a09e3d`.
The policy changes use NOA JSON; CF code, contracts and images were not modified.

Evidence under `integration-results/`:

- Full native campaign: `noa-mini-kube-cbee13fbe2d84639bbcbb23fc69bc62c/evidence.json`.
- Final two-hop response campaign: `noa-mini-kube-response-gates-d73dc09982cc41ee8fc9ddd19f46cfdd/evidence.json`.
- Initial response campaign: `noa-mini-kube-response-gates-e860f21a1fbb41848a858c5b9deea01d/evidence.json`.
- Active HCMs, refused unsafe settings, image identities and final grants:
  `noa-response-fixes-20261127/`.

These are local JSON qualifications, not streaming, general CNI or production
publisher qualification. The controlled raw-socket barrier remains a separate
test of zero bytes while the response decision is held.

## Evidence output

```text
integration-results/noa-mini-kube-<run-id>/evidence.json
integration-results/noa-mini-kube-response-gates-<run-id>/evidence.json
integration-results/noa-mini-kube-shadi-<run-id>/evidence.json
integration-results/noa-mini-kube-shadi-mcp-<run-id>/evidence.json
integration-results/noa-mini-kube-openshell-<run-id>/evidence.json
```

Inspect the top-level `passed`, each successful case and any failed preliminary
attempts before citing a run. Exact image digests remain in `demo-images` and the
operator release bundle. Configuration/unit tests do not establish live behavior.

## Coverage limits

The current automatic Envoy profile governs A2A, MCP tool-call and inspected provider HTTP
routes. Native NOA setup derives explicit verified TLS origination from the real configured HTTPS
provider, with exact SNI/SAN and system CA validation; its upstream cluster must qualify before
business admission. Opaque application HTTPS remains blocked. Full native verification requires
model SDK ALLOW/BLOCK, native pre-call references, CFN/OXP outages and fresh recovery; it cannot
pass by excluding LLM operations or accepting partial coverage. UI ingress remains operational.
Earlier dated LLM results above belong to their former gateway setup. SHADi governs
ingress/A2A and native MCP sender authorization, while LLM calls remain direct.
Native MCP allow/block, CFN outage and recovery were checked separately as above.
OpenShell governs selected inspected HTTP/1.x A2A/MCP/model egress with independent
execution counters; browser ingress, opaque TLS and other protocols remain outside
its coverage. Its native qualification is recorded in the 2026-11-13 campaigns above.
Development CF plaintext exceptions are explicit; policy and audit share the same
CF connection. There is no proxy journal service. Production identity, general bypass
resistance and semantic CASA remain outside this evidence. The scoped eBPF MCP
init guard and the named campaigns' Calico policy checks establish only their
measured boundaries; they do not qualify arbitrary CNIs or production deployments.
The current protected native profile requires its qualified node-guard DaemonSet and trusted proxy
supervisor (ADR 0049); earlier dated campaigns above retain their own platform scope.
The full analysis
workers are configured by default; runs with `NOA_K8S_ANALYSIS_WORKERS=false`
qualify enforcement only, not the omitted analysis pipeline.
