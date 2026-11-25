<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# CI execution blocks

`../../workflows/ci.yml` owns triggers, job/check names, runners, matrices, fork
restrictions, timeouts, permissions and the dependency graph. These local composite
actions hold execution steps; they inherit the caller's environment and token
permissions. Builds use public Go module resolution without Vault credentials or a
private-module token. The [pinned CF revision](../../../docs/specs/enforcement-contract.md#repository-transfer-and-go-module-adoption)
is merged and verified through the public Go proxy and checksum database.
Matrix metadata and publication choices are passed explicitly.

- `native-image`: architecture-native builds/tests, same-commit integration archives
  and qualified release exports.
- `envoy-abi`: actual platform ABI and trace bridge qualification.
- `integration-fixtures`: shared source-built protocol/POSIX fixtures and OpenShell
  HTTP receiver application.
- `integration-suite`: current-run image acquisition and required suites, including
  native OpenShell. Missing prerequisites or evidence fail the suite.
- `publish`: validate all 22 current-revision native image archives and their
  attestations, then publish the 11 multi-architecture images and a digest-pinned Helm chart.

`tooling` runs actionlint on both the workflow and synthetic, never-executed
workflows built from the composite bodies by `scripts/ci/lint-composite-actions.py`.
The aggregate integration check keeps its existing name for branch-rule stability;
its matrix also requires OpenShell.

## Public build and qualification gates

The Go lint/test, native container, Envoy ABI and required integration jobs run on
trusted pull requests, main pushes and manual dispatches. Their former private-CFN
pause has been removed. Existing fork restrictions remain: external fork pull
requests run the public workflow/script, protobuf, Rust/Wasm, SHADi Rust and Helm
checks but skip the trusted build/integration jobs. Pull requests never publish.

Native amd64 and arm64 runners build every release image; the Docker operator and
SHADi host share their architecture's operator build. Integration suites consume
artifacts from their own run and reject skipped required tests. Container and
integration aggregate jobs fail unless their dependencies succeed. Publication
also explicitly requires success from every qualification prerequisite, including
on manual runs; skipped, failed, cancelled or missing gates cannot authorize writes.
Only the publication job receives `packages: write`.

Real CF qualification is separate: `run_live_cf` defaults to `false` and runs only
on explicit manual opt-in, using the configured `integration-cf` environment and
`TEST_CF_ENFORCEMENT_*` secrets. Missing configuration fails that test. Controlled
integration fixtures do not establish live CF or production verification.

## Main and preview publication

All owned images publish under `ghcr.io/ioc-project`; charts publish under
`oci://ghcr.io/ioc-project/charts`. Main pushes publish only after every required
gate succeeds and update the image `latest` aliases alongside SHA/date tags.

A manual dispatch normally validates without publication. Set the boolean
`publish_images` input to `true` to publish the selected branch after the same full
qualification. For example, when explicitly authorized:

```sh
gh workflow run ci.yml --repo ioc-project/enforcement-proxy \
  --ref fix/cognition-fabric-migration -f publish_images=true -f run_live_cf=false
```

The opt-in also enables release archive exports on both native architectures.
Manual publication uses `sha-<full-commit>` and `YYYY-MM-DD-<short-commit>` image
tags and a dated, commit-specific chart prerelease version. It never updates image
`latest` or a stable chart version, even if manually dispatched against main.
Publication promotes the same-run OCI archives with SBOM/provenance attached;
it does not rebuild, consume another run's artifacts or fall back to cached images.
