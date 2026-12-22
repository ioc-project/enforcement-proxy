<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# CI execution blocks

`../../workflows/ci.yml` owns triggers, job/check names, runners, matrices,
timeouts, permissions and the dependency graph. These local composite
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
- `publish`: validate both native archives and their attestations for each image,
  then publish the multi-architecture images and a digest-pinned Helm chart.

`tooling` runs actionlint on both the workflow and synthetic, never-executed
workflows built from the composite bodies by `scripts/ci/lint-composite-actions.py`.
The aggregate integration check keeps its existing name for branch-rule stability;
its matrix also requires OpenShell.

## Public build and qualification gates

The Go lint/test, native container, Envoy ABI and required integration jobs are
configured for all pull requests (including forks), merge queues, main pushes and manual
dispatches. These jobs use public dependencies, read-only repository permissions
and source-built fixtures without repository secrets. Pull requests never publish.
GitHub policy can still prevent a fork run from starting. On 2026-11-25 the
internal repository setting `run_workflows_from_fork_pull_requests` was false;
enabling it was rejected with `Policy is forbidden by entity owner`. An owner
must allow fork workflows at the organization/enterprise level before enabling
them here. Require maintainer approval and keep write tokens and parent-repository
secrets/variables disabled. Workflow support alone does not override this policy.

`ci-summary` requires success from every mandatory gate, including the container
and integration aggregators. A skipped or neutral mandatory check fails; a missing
check remains pending until it appears or the workflow times out. Optional live CF
and publication checks may skip. Keep job names and `scripts/ci/ci-summary.cjs`
aligned when adding or renaming gates.

Every release runtime includes the project Apache-2.0 license at
`/usr/share/licenses/enforcement-proxy/LICENSE.txt`. The eBPF classifier and loader
declare Apache-2.0 consistently; the classifier uses no GPL-only helpers and its
load/packet-policy qualification runs on both native Linux kernels.

Native amd64 and arm64 runners build every release image; the Docker and Kubernetes
operator targets share their architecture's Go build. Integration suites consume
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

The [eight proxy images](../../../deployments/images.md#registry-tags-and-complete-references)
publish as `ghcr.io/ioc-project/ioc-<component>`. Charts publish under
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

## CLI publication to PyPI

The GitHub `pypi` environment restricts deployments to `main`. Before the first
release under `ioc-proxy-cli`, register a pending Trusted Publisher for this
project name. An organization that owns the project can manage its publisher
from the project's **Publishing** page. [PyPI setup](https://docs.pypi.org/trusted-publishers/creating-a-project-through-oidc/)

| PyPI field | Value |
| --- | --- |
| PyPI project name | `ioc-proxy-cli` |
| GitHub owner | `ioc-project` |
| Repository name | `enforcement-proxy` |
| Workflow name | `publish-cli.yml` |
| Environment name | `pypi` |

**Publish ioc-proxy-cli to PyPI** runs on every push to `main`. The first
release uses the bootstrap version in `cli/pyproject.toml`. For subsequent
releases, Python Semantic Release reads Conventional Commits that change
package files and derives the next version from `ioc-proxy-cli-v*` tags. If
there is no releasable change, the workflow skips the build and publication.
The workflow builds the wheel and sdist with the selected version. Builds
from the tagged source derive the same version from Git.

The resolver rejects a latest release tag outside the current commit history.
CLI 0.10.0 has one exception. The published 0.9.0 tag stays on `c6cf8afb`.
Only a commit with the single parent `0aa02510`, the amended revision, can
publish 0.10.0 through this exception. The [version script](../../../scripts/ci/cli-release-version.sh)
checks both full commit IDs. Subsequent releases use the normal ancestry check
and version calculation.

The workflow uploads via OIDC and tags the source commit once both files are
present. It verifies the SHA-256 of each file already on PyPI for the selected
version. It can finish a partial release after a newer version ships when the
files already on PyPI match the original distributions. A version older than
the latest on PyPI must already have a matching file there before it can resume.

After an upload or tagging failure, use **Re-run failed jobs** on the same run.
Repeating all jobs on that run also reuses the retained distributions and their
version when the artifact is available. An upload retry sends only the missing
files.

For a manual run on `main`, the optional `version` input asserts the version
you expect. With `publish` disabled (the default), the workflow builds and tests
the distributions and saves them as a GitHub Actions artifact. Enable
`publish` to upload the validated distributions and tag the source commit.
[Workflow](../../workflows/publish-cli.yml)
