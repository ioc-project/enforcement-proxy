# scripts/

Developer, documentation and runtime helpers, grouped by responsibility. Run commands
from the repository root; the Make targets remain the main entry points.

| Helper | Purpose |
|---|---|
| [docs/](docs/) | Generate/check Beads and ADR views; publish Markdown to Confluence |
| [beads/](beads/) | Install the shared hook chain and synchronize curated GitHub issues |
| [demos/](demos/) | Dispatch demo commands and run the NOA Kubernetes lifecycle |
| [runtime/](runtime/) | Launch the enforcement runtime with shared audit services and external CF |
| [deploy/](deploy/) | Minikube qualification commands and Helm release staging |
| [proto/](proto/) | Generate proxy-owned audit stubs through pinned tooling containers |
| [ci/go-build-cache.sh](ci/go-build-cache.sh) | Restore/save the BuildKit Go compiler cache through the runner filesystem |
| [integration/](integration/) | Provision disposable integration fixtures and exercise Envoy/SHADi gates |

Tests for these helpers live in [`tests/`](../tests/), including
`test_dev_commands.py` and `test_demo_compose.py`.

## Demo launcher

`make demo name=noa adapter=envoy infra=docker action=up`
dispatches through `demos/demo.sh`. Use `make demo-help` for available actions,
or read the [demo launcher guide](../demos/README.md).
The script validates supported combinations and provides `doctor`, `status`,
bounded `logs`, readiness waits and `build=false` image reuse. NOA Kubernetes
uses [demos/run-noa-mini-kube.sh](demos/run-noa-mini-kube.sh) through `infra=mini-kube adapter=envoy|shadi`; see
the [runbook](../demos/mini-kube/noa/README.md). Unsupported combinations fail without a Docker fallback.

## Following proxy decisions

Set `LOG_FORMAT=json` or `LOG_FORMAT=console`, `LOG_LEVEL` (default `info`), and
nonempty `NO_COLOR` to disable console colors in the selected Compose environment.
Use `make demo name=noa adapter=envoy action=logs` or `make dev adapter=envoy action=logs`
to follow the running stack. The [workflow guide](../docs/specs/proxy-workflows.md)
connects `headers.received`, CFN request/response and final application/cancellation
logs to the implemented Envoy and SHADi paths.
## Runtime flavor selection

The AgentBridge runtime profile runs the mTLS authorization API, not a SLIM relay.
Trusted hosts are provisioned separately. For a full local setup use `make demo name=noa action=up` (Envoy by default, or
`ADAPTER=shadi`). Re-running `up` switches NOA workloads without deleting shared
audit history; repeat the selection for `verify`.
See the [NOA demo commands](../demos/docker-compose/noa/README.md).
`adapter=envoy` continues to use the existing filter and Wasm path.

Use `make dev adapter=shadi|envoy action=up|doctor|config|build|status|logs|down`.
Defaults match demos: SHADi, Docker, `up`, `build=true`; use `build=false` for existing images.
The launcher requires a sidecar route specification only for Envoy. It refuses
mixed existing adapter containers in this project; use
`make dev action=down` before switching. Down includes both profiles
and retains data volumes. `doctor` performs read-only prerequisite checks, not live CF validation.
See the [deployment guide](../deployments/README.md#enforcement-runtime-compose-opt-in).

## Envoy composition E2E

Run `python3 scripts/integration/composed_envoy_e2e.py` with Docker and `GITHUB_TOKEN`
available. It builds current-source Go mediation-core/filter, Rust Wasm and the published-CF-contract
fixture, then provisions isolated containers, a disposable PostgreSQL database and random loopback
ports. `--output PATH` selects the evidence directory (default `integration-results/composed`).
All containers and the private network are removed on success or failure; failure logs are retained.

The driver verifies inbound/outbound traceparent injection, allow, explicit block and fail-closed
CF `Unavailable`, connected upstream reset/timeout as attempted, real upstream 503 as completed,
independent upstream invocation counts (zero on denial), exactly seven final
mediation-core/PostgreSQL records and zero observed journal drops/failures/depth after drain. It writes
per-request latency observations without inventing a production SLO. The CF fixture uses the pinned
published Go contract; **this is integration acceptance, not production CF/CE qualification**.
See [deployment acceptance](../deployments/README.md#composed-envoy-acceptance).

`--skip-build` uses prebuilt images; the caller must establish source freshness. Override tags with
`COMPOSED_MEDIATION_CORE_IMAGE`, `COMPOSED_SIDECAR_IMAGE`, `COMPOSED_WASM_IMAGE` and
`COMPOSED_FIXTURE_IMAGE`. The low-level `envoy_composition_e2e.py` driver also accepts a prepared
isolated fixture through `ENVOY_COMPOSITION_E2E=1`, `ENVOY_E2E_JOURNAL_URL`,
`ENVOY_E2E_ADMIN_URL`, `ENVOY_E2E_COUNTS_URL` and seven route settings:
`ENVOY_E2E_INBOUND_ALLOW_URL`, `ENVOY_E2E_OUTBOUND_ALLOW_URL`, `ENVOY_E2E_BLOCK_URL`,
`ENVOY_E2E_CF_FAILURE_URL`, `ENVOY_E2E_UPSTREAM_RESET_URL`, `ENVOY_E2E_UPSTREAM_TIMEOUT_URL`
and `ENVOY_E2E_UPSTREAM_503_URL`. The reset handler closes an established connection without
response headers; the timeout handler waits for cancellation without responding. The route
timeout must expire before the driver’s 10-second HTTP deadline.
Its counter endpoint must expose `upstream` path counts and `cf` destination counts, starting empty;
it expects the fixture routes and identities generated by the provisioner. It is not an arbitrary
production probe and does not test every shutdown/cancellation path or establish SLIM support.

## Istio active-span bridge regression

`integration/istio_trace_bridge_e2e.py` runs the exact pinned Istio Envoy binary
with current Linux Go/Wasm artifacts, preserve-mode Wasm and the operator's native
active-ID bridge configuration. It creates unique Docker containers/network and
random loopback ports, then removes them on success or failure. It does not use a
Kubernetes cluster or OXP. CF, journal, upstream and OTLP endpoints are isolated
protocol fixtures; this is not real CF/CE or persistent-journal qualification.

Build `backend/integration/tracebridgefixture` for the same Linux architecture as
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
malformed/duplicate/empty carriers, spoofed internal headers and boundary child links.
Provider-default exporter batching is retained; only the fixture listeners' sampling
percentages differ to exercise both decisions.

The native ABI CI lane runs this on AMD64 and ARM64. It also runs
`--without-bridge --expect-negative-control` into a separate directory: success in
that mode requires the precise expected missing-bridge failures and passing original-
carrier controls. Setup errors or unrelated test failures do not satisfy the control.

## SHADi sender E2E

`make shadi-integration` builds the current sender host, mTLS adapter, mediation-core
and CF-contract fixture, then creates a disposable SLIM/PostgreSQL environment.
It requires Docker and `GITHUB_TOKEN` with private CF module read access. No sibling
PoC checkout or SHADi fork is used. `make shadi-test` checks the Rust workspace.

The gate verifies allow, deny, CF outage, concurrent correlation, distinct activity
and send spans, linked replies through the real BFF, and independent receiver
execution counts.
Evidence goes to `integration-results/shadi-verifier/`; containers are removed
on success or failure. This does not prove real CF/OXP demo qualification, external
receiver authorization, universal containment, or governed LLM/MCP traffic.

## Documentation generation

```sh
bd export -o .beads/issues.jsonl
python3 scripts/docs/generate_docs.py
make docs-beads-check
```

Only export after local Dolt/export reconciliation. Normal sync uses `bd dolt pull/push` under the
active authorization policy. Never overwrite an export containing records absent from local Dolt.
The generator reads the export, not the database, and makes no network calls or issue mutations.
Generated pages are snapshots; pending remote sync means other checkouts may still differ.

## Reproducible integration gates

`make integration-images && make integration-test` requires Docker, Go 1.25.9 or newer,
Python 3 and `GITHUB_TOKEN` with read access to the private pinned CF Go module. Host Go
must also be authenticated for that module. Image credentials use BuildKit secrets.
The runner provisions disposable dependencies, records Go JSON test events and container
logs in `integration-results/`, and removes its containers, network and database volume.
Tests run with `-count=1`; missing, skipped or failed required tests fail the gate.

- PostgreSQL 17.6: actual migrations, persistence, duplicate IDs, metadata, captures and
  injected-form ordering through the repository integration test.
- Envoy contrib 1.38.0: the freshly built Go filter installer, real TLS peer binding,
  route/cluster binding and independent CF/upstream counters. Its CF is a controlled
  implementation of the published contract, not a production CF deployment.
- SHADi: direct host-to-host SLIM, synchronous sender authorization, linked replies
  through the real mediation-core/PostgreSQL path, using a CF contract fixture.
  See the sender E2E section above. Retired native MCP relay tests are no longer a gate.
- Composed Envoy: `scripts/integration/composed_envoy_e2e.py` provisions the published-CF-
  contract fixture, real mediation-core/journal/PostgreSQL and composed filters; see its
  runner output and the deployment guide for the measured acceptance boundary.

For a focused run use `python3 scripts/integration/run_integration.py postgres` or `envoy`.
Envoy requires the image built by `make integration-images` (override:
`ENVOY_PEER_BINDING_IMAGE`). Use `make shadi-integration` for the sender gate.

The `integration` CI job gates main image publication and runs on trusted same-repository
pull requests/pushes. Fork pull requests cannot access private-module app credentials,
so the Go/container/integration jobs explicitly skip; public Proto and Wasm checks still
run. A fork's green checks therefore do not establish integration qualification. A
trusted branch run is required before release; `pull_request_target` is not used.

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

The [chart guide](../deployments/helm/ioc-enforcement-proxy/README.md) owns the explicit install
commands and ADR 0035 qualification checklist. Kubernetes qualification requires real CF and a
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
`backend/integration/tracebridgefixture`) and a new `--output` directory. It
checks local origin, remote spoofing, Pod replacement/revocation and sampled,
unsampled, original and malformed HTTP carriers, with independent CF/upstream
counts and final journal records. The CF and journal are fixtures; this is not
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
waits up to 40 minutes for that publication, then copies the nine exact
`sha-<commit>` image indexes to the version tag and verifies all digests. It does
not rebuild images, change `latest`, or version the Helm chart. An existing
version tag pointing to different content fails before promotion begins.

The run retains `release-images.json` as evidence. A failed partial promotion can
be retried: already-matching tags are accepted. Git tags created using an Actions
`GITHUB_TOKEN` do not trigger another workflow; use a user/app token for that case
or dispatch the retry explicitly. GitHub release notes/publication are separate.
