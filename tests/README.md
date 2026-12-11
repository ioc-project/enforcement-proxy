<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Python test suite

Run commands from the repository root. The suite uses standard-library `unittest`;
manifest checks also require Helm, the Docker Compose CLI and the pinned dependencies
in `tests/requirements.txt` (`python3 -m pip install -r tests/requirements.txt`). Launcher
fixtures use local HTTP sockets and fake Docker/Kubernetes commands. Some checks
require a C compiler for packet-policy fixtures. The Demo CE configuration check
starts a disposable Docker container and skips if its image is unavailable;
credential cleanup requires Linux root and otherwise skips.

| Directory | Scope |
| --- | --- |
| `demos/` | Compose demos, launchers, bootstrap, CF contracts and qualification helpers |
| `demos/minikube/` | NOA Minikube rendering, adapter topology, onboarding, platform and image preparation |
| `deployments/` | Helm charts, standalone Compose, image selection and MCP ingress guard |
| `tooling/` | Developer commands, CI, documentation generation and publication helpers |
| `support/` | Shared fixtures, including the fake CFN management plane |

Run all repository Python tests under `tests/`, including every group below:

```sh
make python-test
# Equivalent:
python3 -m unittest discover -s tests
```

Run a group or one module:

```sh
python3 -m unittest discover -s tests/demos -t .
python3 -m unittest discover -s tests/demos/minikube -t .
python3 -m unittest discover -s tests/deployments -t .
python3 -m unittest discover -s tests/tooling -t .
python3 -m unittest tests.deployments.test_kubernetes_chart
```

The setup CLI has its own package suite under `cli/tests/`. Run `make cli-check`
with the CLI development environment installed; it is separate from `make python-test`.
See the [CLI development guide](../cli/README.md).

The CLI suite includes compatibility checks against rendered Compose and
Kubernetes inputs, secret-free diagnostics and pre-enrollment blockers. Shared
application tests now live under `demos/applications/<demo>/tests`, separately
from this repository's launcher tests. With their declared dependencies installed:

```sh
PYTHONPATH=demos/applications/example-mas python3 -m pytest demos/applications/example-mas/tests
PYTHONPATH=demos/applications/noa python3 -m unittest discover -s demos/applications/noa/tests
python3 scripts/demos/sync_application_assets.py --check
```

See [application sources and dependencies](../demos/applications/README.md).

Keep `__init__.py` in each test directory so recursive discovery includes it.
Use module invocations rather than executing test files directly. Put shared
fixtures in `support/`; keep module-specific fixtures beside their tests.

Backend Go tests live in `tests/` child packages of their owning components (`make backend-test`). NOA UI
tests remain with the demo application. Live integration and kernel
qualification drivers stay in `scripts/integration/` and are run explicitly;
passing this Python suite does not qualify a live CF/SCOPE deployment.

Each backend `tests/` directory is a separate Go package. Use recursive targets such as
`go test ./internal/operator/...` to include its child suites; a command targeting only
the implementation package does not run them. External-service suites live under
`backend/tests/integration/` and retain their opt-in environment settings. See the
[backend test layout](../backend/tests/README.md).

The main-based Beads tests use real temporary Git repositories and the embedded Beads database.
Run `python3 -m unittest tests.tooling.test_beads_main_sync` with Beads 1.1.2 installed.
Database integration cases skip when `bd` is unavailable; snapshot-comparison tests still run.
The fixtures include an advertised legacy Dolt ref, pending task edits, failed bootstrap,
main advancing before export, stale relationships and Git hook guards.
