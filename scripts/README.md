<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# scripts/

Developer, documentation and runtime helpers, grouped by responsibility. Run commands
from the repository root; the Make targets are the development entry points.
Generic image-based MAS installation uses the [setup CLI](../cli/README.md);
its Python package and bundled resources live in `cli/`. Demo launchers below
retain their application-specific native runtimes.

Envoy and OpenShell are the supported adapters. [ADR 0051](../docs/decisions/0051-retire-shadi-flavor-for-oss.md)
retires SHADi and its native MCP/SLIM tooling; removed adapter selections fail explicitly
without fallback. Historical sender-host tests are not current build or qualification gates.

[ADR 0050](../docs/decisions/0050-retire-envoy-boundary-activity-publication.md)
separately retires Envoy boundary activity publication. The Istio span-bridge gate below
tests transport correlation and native tracing, not proxy-owned activity evidence publication.

| Helper | Purpose |
|---|---|
| [docs/](docs/) | Generate/check Beads and ADR views; publish Markdown to Confluence |
| [beads/](beads/) | Install the shared hook chain and synchronize curated GitHub issues |
| [demos/](demos/) | Dispatch demo commands and run the NOA Kubernetes lifecycle |
| [runtime/](runtime/) | Launch the enforcement controller and adapters with direct audit delivery to external CFN |
| [deploy/](deploy/) | Minikube qualification commands and Helm release staging |
| [proto/](proto/) | Generate external OpenShell bindings through pinned tooling containers |
| [ci/go-build-cache.sh](ci/go-build-cache.sh) | Restore/save the BuildKit Go compiler cache through the runner filesystem |
| [integration/](integration/) | Offline regression checks and explicit real-deployment qualification |

Tests for these helpers live in [`tests/`](../tests/), including
the runtime command, deployment image and chart regression suites.

## Demo launcher

`make demo name=noa adapter=envoy infra=docker action=up`
dispatches through `demos/demo.sh`. Use `make demo-help` for available actions,
or read the [demo launcher guide](../demos/README.md).
The script validates supported combinations and provides `doctor`, `status`,
bounded `logs`, readiness waits and `build=false` image reuse. NOA Kubernetes
uses [demos/run-noa-mini-kube.sh](demos/run-noa-mini-kube.sh) through `infra=mini-kube adapter=envoy|openshell`; see
the [runbook](../demos/mini-kube/noa/README.md). Unsupported combinations fail without a Docker fallback.

Application build contexts and tests are shared per demo under
[`demos/applications/`](../demos/applications/README.md). The installed CLI checks
native application compatibility before proxy enrollment. After changing NOA
wrapper sources, run `python3 scripts/demos/sync_application_assets.py` to update
the standalone Helm package; `--check` validates those assets without writing.
`make demo-unit-test` checks the packaged assets before running demo tests.

## Following proxy decisions

Set `LOG_FORMAT=json` or `LOG_FORMAT=console`, `LOG_LEVEL` (default `info`), and
nonempty `NO_COLOR` to disable console colors in the selected Compose environment.
Use `make demo name=noa adapter=envoy action=logs` for the existing demo stack.
`make dev action=logs` follows the automatic setup controller; generated adapter containers
retain their per-request Docker logs. The [workflow guide](../docs/specs/proxy-workflows.md)
connects Envoy's `headers.received`, CFN request/response and final application/cancellation
logs to its HTTP lifecycle. OpenShell's authorization and linked supervisor response
observations have separate evidence semantics; they do not prove receiver execution.

## Automatic adapter runtime

Use `make dev action=up|doctor|config|build|status|logs|down` with `RUNTIME_ENV`
selecting the protected installation env. That file owns `RUNTIME_ADAPTER=envoy|openshell`,
`RUNTIME_IDENTITY_FILE` and `RUNTIME_IMAGES`; this native launcher has no parallel adapter/image
selectors. The generic `ioc-proxy-cli init` command separately records its selections
in installation YAML and supplies the native inputs. The owner supplies one canonical identity YAML and existing native
Compose context (`COMPOSE_FILE`, `COMPOSE_PROJECT_NAME`, `COMPOSE_ENV_FILES`).
The backend compiles and continuously reloads private setup; no owner setup JSON,
route table, host registry or flavor variable is required.

`doctor`/`config` validate native Compose and print scoped metadata without contacting
CF or starting services. `up` prepares the selected images and enrolls the context
in one shared supervisor. `down` unenrolls only that project and waits for retirement,
retaining application data and unrelated MAS workers. Private launch metadata lives
under `.ioc-runtime` beside the installation env, or `RUNTIME_STATE_DIRECTORY`.
Authoritative inventory, credentials, generations and control state stay on a native
persistent Docker volume. Linux and Docker Desktop use the same packaged controller;
the public launcher needs no host Go/Cargo toolchain. See the
[installation guide](../deployments/compose/enforcement-proxy-runtime/README.md).

## Envoy composition E2E

`python3 scripts/integration/composed_envoy_e2e.py` creates an isolated
Envoy/Go/Wasm and direct CFN audit adapter test. It uses the published CF
protocol test double and independent upstream execution counts. It requires no
NOA deployment, real CF/CE, owner credentials or application data. The harness
uses test-only configuration under `scripts/integration/config`; these files are
never deployment templates.

Both native filter directions bind the exact SidecarSpec checksum and a bounded,
atomically renewed test activation lease. Checks cover allow/block, CF errors,
upstream reset/timeout/503, exact final records and zero CFN delivery drops. Required CI
suites fail on missing/skipped tests. These protocol tests do not establish
physical controller qualification, real CF policy behavior or demo acceptance.

## Istio active-span bridge regression

`integration/istio_trace_bridge_e2e.py` runs the exact pinned Istio Envoy binary
with current Linux Go/Wasm artifacts, preserve-mode Wasm and the operator's native
active-ID bridge configuration. It creates unique Docker containers/network and
random loopback ports, then removes them on success or failure. It does not use a
Kubernetes cluster or SCOPE. CF disposition/audit, upstream and OTLP endpoints are isolated
protocol fixtures; this is not real CF/CE or production CFN qualification.

Build `backend/tests/fixtures/tracebridgefixture` for the same Linux architecture as
the selected runtime (`CGO_ENABLED=0 GOOS=linux go build` from `backend`), and
prepare the sidecar plugin and Wasm installer image through the normal build paths.
Then run:

```sh
python3 scripts/integration/istio_trace_bridge_e2e.py \
  --plugin /path/to/ioc_sidecar_core.so \
  --fixture-binary /path/to/tracebridgefixture \
  --wasm-image ioc-enforcement-traceparent:dev \
  --output integration-results/istio-trace-bridge-positive
```

The output directory must not exist, preserving previous attempts. The default
runtime is the digest-pinned Istio proxy; `--envoy-image` is an explicit override.
Evidence includes artifact hashes, bootstrap/config dump, exact submitted bodies,
filter logs, CF requests, audit records, counted upstream headers/bodies and decoded
OTLP spans. Cases cover sampled/unsampled roots, fixed carriers and tracestate,
malformed/duplicate/empty carriers and spoofed internal headers.
Provider-default exporter batching is retained; only the fixture listeners' sampling
percentages differ to exercise both decisions.

The native ABI CI lane runs this on AMD64 and ARM64. It also runs
`--without-bridge --expect-negative-control` into a separate directory: success in
that mode requires the precise expected missing-bridge failures and passing original-
carrier controls. Setup errors or unrelated test failures do not satisfy the control.

## Documentation generation

```sh
python3 scripts/beads/main_sync.py export
python3 scripts/docs/generate_docs.py
make docs-beads-check
```

Synchronize against the committed main snapshot with
`python3 scripts/beads/main_sync.py sync` before task edits, then use the guarded
export above. Local Dolt is disposable; the retired `refs/dolt/data` pull/push
workflow is not a source of truth. The generator reads the committed-format export,
not the database, and makes no network calls or issue mutations. See
[Beads synchronization](../docs/README.md#beads-synchronization) for prerequisites,
conflict handling and publication boundaries.

## Reproducible integration gates

`make integration-images && make integration-test` requires Docker, Go 1.26.11 or newer,
Python 3 and access to the public pinned CF Go modules. Module builds require no
GitHub token or Vault credentials. Private application images retain their registry access requirements.
The runner provisions disposable dependencies, records Go JSON test events and container
logs in `integration-results/`, and removes its containers and network.
Tests run with `-count=1`; missing, skipped or failed required tests fail the gate.

- Direct CFN audit: append/receipt validation, bounded volatile delivery, rejection and recovery.
- Envoy contrib 1.38.0: the freshly built Go filter installer, real TLS peer binding,
  route/cluster binding and independent CF/upstream counters. Its CF is a controlled
  implementation of the published contract, not a production CF deployment.
- Composed Envoy: isolated Go/Wasm and protocol fixtures exercise the HTTP adapter,
  direct CFN append/readback and independent upstream effects. `make integration-envoy`
  also runs the response decision barrier against those same Envoy and plugin images,
  then the canonical controller and MCP lifecycle drivers with `--adapter envoy`.
  Real CF/CE qualification remains separate from these fixture gates.

- Native OpenShell: `make integration-openshell` starts an authenticated pinned
  NVIDIA gateway, bootstraps the middleware and migrates three original Compose
  applications through the public controller to actual network-none/nonroot
  sandboxes. It verifies A2A/MCP/LLM ALLOW/BLOCK with independent receiver counts,
  linked response-body audit readback, raw TCP/alternate-route denial, concurrency,
  CF/middleware faults with valid unchanged activation leases, controller restart
  and native retirement. Evidence is written to `integration-results/openshell/`.
  Its CF endpoint implements the published contract in memory; this is not a real
  CFN/CE/SCOPE or external-model campaign. Unsupported host isolation, missing images
  or missing evidence fail rather than skip.

OpenShell's owner fixture is under `scripts/integration/openshell/`; private gateway
trust material is temporary and is not uploaded as evidence. Immutable NVIDIA pins
are kept aligned with the qualified demo release. Override
`CONTROLLER_OPERATOR_DOCKER_IMAGE`, `CONTROLLER_APPLICATION_IMAGE`,
`OPENSHELL_APPLICATION_IMAGE` and `OPENSHELL_INTEGRATION_MIDDLEWARE_IMAGE` when
selecting prepared images. `INTEGRATION_IMAGES_PREBUILT=1` only inspects source-built
images; CI's strict loader accepts archives from the current run and commit,
including the OpenShell middleware and probe, with no release-tag fallback.

For a focused run use `python3 scripts/integration/run_integration.py services` or `envoy`.
Envoy requires the image built by `make integration-images` (override:
`ENVOY_PEER_BINDING_IMAGE`). Use `make integration-envoy` for composition and controller
lifecycle checks, or `make integration-openshell` for the native sandbox/middleware gate.

### CI availability

The private CFN pause has been removed and builds no longer depend on Vault.
Public retrieval of the [pinned CF modules](../docs/specs/enforcement-contract.md#repository-transfer-and-go-module-adoption)
is verified through the public Go proxy and checksum database. All PRs, including
forks, merge queues, main pushes and manual runs execute Go, native image, ABI and
integration gates alongside the other checks. PR jobs use read-only permissions
and no repository secrets; `pull_request_target` is not used. `ci-summary` requires
each mandatory gate to succeed and waits for missing checks. Skipped or neutral
mandatory gates block merging; only optional checks may skip. Organization policy
currently blocks starting fork workflows on the internal repository; see the
[CI execution guide](../.github/actions/ci/README.md)
for the remaining owner setting.

Publication requires every prerequisite to succeed and retains both native
architectures, revision labels, SBOM and provenance. Main pushes publish all images
and Helm to `ghcr.io/ioc-project`. A manual run with `publish_images=true` publishes
commit/date tags and a unique chart version while preserving `latest`.
See the [CI execution guide](../.github/actions/ci/README.md) for the dispatch command.

Real CF is a separate manual `workflow_dispatch` input, `run_live_cf`, using the
`integration-cf` GitHub environment. Configure its `TEST_CF_ENFORCEMENT_ADDRESS`,
`TEST_CF_ENFORCEMENT_MAS_ID`, `TEST_CF_ENFORCEMENT_SOURCE_AGENT_ID`,
`TEST_CF_ENFORCEMENT_DESTINATION_AGENT_ID`, `TEST_CF_ENFORCEMENT_TRACE_ID` and
`TEST_CF_ENFORCEMENT_SPAN_ID` secrets. Use a trace/span pair for the activity being evaluated.
The runner must reach that endpoint with publicly trusted TLS; this smoke test does
not currently configure mTLS or private CA roots. Missing configuration fails explicitly.
Run locally with these variables and `make integration-cf`; local plaintext requires
explicit `TEST_CF_ENFORCEMENT_ALLOW_PLAINTEXT=true`. The test accepts allow or block from
one real reference-only CF request. It is neither a full live CF/CE qualification nor a
replacement for the controlled acceptance suite, and is excluded from the default gate.

## Kubernetes Envoy qualification

The [chart guide](../deployments/helm/ioc-enforcement-proxy/README.md) owns native installation
inputs; the [deployment specification](../docs/specs/helm-adapter-selection.md) owns
the release qualification requirements. Kubernetes qualification requires real CF and a
production CE profile. The Compose fixture tooling above remains useful for adapter regression,
but its output must not be presented as Kubernetes or production CF/CE qualification.

[`deploy/minikube-enforcement-proxy.sh`](deploy/minikube-enforcement-proxy.sh) provides `build`, `load`, `deploy`,
`wait` and `run` commands for the explicit chart. `run` performs the full local sequence and is
exposed as `make minikube-run`. It requires a deployment values file plus pre-created referenced
Secrets and never installs credentials or a CF fixture.

### Protected Istio local outbound identity

`integration/istio_trace_bridge_e2e.py --local-workload` runs the current Linux plugin and
preserve-mode Wasm in unique disposable Docker resources using the pinned Istio
Envoy binary. Supply `--plugin`, `--wasm`, `--fixture-binary` (built from
`backend/tests/fixtures/tracebridgefixture`) and a new `--output` directory. It
checks local origin, remote spoofing, Pod replacement/revocation and sampled,
unsampled, original and malformed HTTP carriers, with independent CF/upstream
counts and final CFN audit records. The CF enforcement/audit endpoints are fixtures; this is not
Kubernetes admission/CNI, real mesh mTLS or production release qualification.
See the [identity contract](../docs/specs/enforcement-contract.md#istio-local-outbound-identity).

## Versioned GHCR promotion

The `Promote versioned GHCR images` workflow runs on tag creation, using the
workflow present in the tagged commit. It also supports manual retry against
main with an existing version tag. A tag on an older commit that does not contain
this workflow needs this one-time manual dispatch; checkout cannot change which
workflow GitHub discovers for a tag event.

Create a version tag such as `0.0.1-alpha` (optional `v` prefix is preserved in the
image tag). The tagged commit must be an ancestor of main and have a successful
main-push CI run whose GHCR publication job completed successfully. Promotion
waits up to 40 minutes for that publication, then copies the exact image indexes
recorded in that run's release manifest to the version tag and verifies all digests. It does
not rebuild images, change `latest`, or version the Helm chart. An existing
version tag pointing to different content fails before promotion begins.

The run retains `release-images.json` as evidence. A failed partial promotion can
be retried: already-matching tags are accepted. Git tags created using an Actions
`GITHUB_TOKEN` do not trigger another workflow; use a user/app token for that case
or dispatch the retry explicitly. GitHub release notes/publication are separate.

## GitHub Projects enrollment

The [issue enrollment workflow](../.github/workflows/add-to-ioc-project.yml) is
opt-in for the current repository organization. It has no legacy Vault dependency
or hardcoded project in another organization. Configure these inputs before enabling it:

| Input | Purpose |
|---|---|
| `IOC_PROJECT_SYNC_ENABLED` repository variable | Set to `true` only after configuration; otherwise enrollment is paused. |
| `IOC_PROJECT_URL` repository variable | Exact organization project URL under the current repository owner. |
| `IOC_PROJECT_APP_ID` repository variable | GitHub App installed in that organization, with access to the repository and project. |
| `IOC_PROJECT_APP_PRIVATE_KEY` repository secret | Private key for that App; never place it in source or a variable. |

The App needs organization Projects write access and repository Issues read access.
The workflow validates configured inputs, creates an installation token for the
current repository owner, and enrolls newly opened issues. Existing issues are
not backfilled by this workflow. An enabled but incomplete configuration fails
explicitly before token creation. Beads-to-GitHub issue synchronization is a
separate workflow and does not need these project credentials.
