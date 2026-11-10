# Helm adapter selection implementation plan

Historical implementation plan (2026-10-09). The sequence and execution evidence below are retained
as history; `9ux` is closed and PR #333 was merged. Current requirements and qualification gaps
live in the [spec](helm-adapter-selection.md) and Beads. The original pending PR/cluster notes
below describe that execution date, not today's main status. The shared journal/database/UI resources
below are historical: [ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md)
removes them from the current chart.

**Goal:** Install either Envoy or the SHADi verifier with shared audit/UI resources and external CF/OXP.
**Architecture:** Mutually exclusive templates in the existing chart. Preserve Envoy defaults and resource identities; reference existing TLS Secrets.
**Tech stack:** Helm, Kubernetes YAML, Python unittest, Bash, GitHub Actions.
**Spec:** [Helm adapter selection](helm-adapter-selection.md).

## Global constraints

- No CF/OXP, trusted hosts, demo fixtures or credential generation in this chart.
- No cluster apply, commit or push as part of local implementation.
- Envoy is the default; shared mediation-core/database/PVC/UI identities do not change.
- SHADi requires mTLS, fail_closed and a CF deadline below four seconds.

## Review focus

- Missing/invalid adapter configuration must fail before deployment.
- SHADi must not inherit Envoy-only required configuration or deploy its resources.
- Adapter changes must not rename persistent/shared resources.
- Release preparation must pin the image actually rendered, including SHADi.
- Local helpers must build/load the selected adapter and shared runtime images, not silently deploy the other one.

## Task 1: Chart selection and security

Files: `values.yaml`, `templates/{_helpers.tpl,configmap.yaml,proxy.yaml,services.yaml,shadi.yaml}`, example host registry, `tests/deployments/test_kubernetes_chart.py`.
Interface: `adapter`, `images.shadi`, `shadi.{config,tlsSecret,replicaCount,resources}`; existing `proxy.*` and `journal.*` settings.

- [ ] Write render tests for SHADi-only resources, shared names/UI, TLS mounts, invalid adapter/config/posture/deadline and rejected application composition.
- [ ] Run `python3 -m unittest tests.deployments.test_kubernetes_chart`: expect failures because SHADi still requires Envoy configuration.
- [ ] Add adapter validation and mutually exclusive resources. Render a private 8443 verifier with separate server/journal credentials, bounded settings and listener probes.
- [ ] Run the complete Helm test module: expect success for both adapters.

## Task 2: Release and local/CI entry points

Files: `scripts/deploy/{prepare_helm_release.py,minikube-enforcement-proxy.sh}`, `Makefile`, CI Helm step, `tests/deployments/test_images.py`, helper tests.
Interface: immutable `images.shadi`; `KUBERNETES_ADAPTER=envoy|shadi`, aligned Make `adapter` argument for Kubernetes targets.

- [ ] Extend release tests to assert five image digests and render SHADi from the packaged chart; test helper command selection using controlled external command doubles.
- [ ] Run targeted tests: expect missing SHADi digest/helper selection failures.
- [ ] Include SHADi in image replacement; make local build/load/deploy adapter-aware, with deployment preflight before startup.
- [ ] Lint/render both flavours in CI via the canonical Make gate.
- [ ] Run targeted tests and `make helm-lint`: expect success, without applying to a cluster.

## Task 3: Documentation and verification

Files: chart/deployment README, spec status, Beads export/generated views.

- [ ] Document external host integration, secure inputs, adapter switching and qualification limits.
- [ ] Run `make check`, workflow validation, both Helm renders and inspect the diff.
- [ ] Record evidence and self-review separately; no Kubernetes runtime qualification claim.
- [ ] Inspect PR #333 failing GHA logs and address the failures requested by Rafael after Helm implementation.

## Execution evidence — 2026-10-09

All three implementation tasks are complete locally. Beads owns current work status;
the checklist above records the original execution sequence, not a second task tracker.

- `make check`: passed, including 146 Python tests and Go vet/build/tests.
- `make demo-test`: passed; SRE timer regression now cancels refresh after unmount.
- Helm, release and workflow modules: 32 tests passed; both adapters lint/render.
- Explorer: 13 browser E2E passed; rapid edits regression failed before the fix and
  six repeated rapid/ordinary filter scenarios passed after it.
- Wasm: four Rust tests and the release Wasm build passed with its independent lockfile.
- `make integration-test`: all three actual-service fixture suites passed.
- Self-review only (no subagent tool): mounts, adapter exclusivity, shared names,
  digest pinning, helper selection, required CI aggregation and QEMU scope checked.

No Kubernetes deployment or runtime qualification, commit or push was performed.
GHA fixes are local: remote checks still refer to the previous PR commit.
