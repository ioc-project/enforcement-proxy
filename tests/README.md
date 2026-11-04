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

Run all Python tests, including every group:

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

Keep `__init__.py` in each test directory so recursive discovery includes it.
Use module invocations rather than executing test files directly. Put shared
fixtures in `support/`; keep module-specific fixtures beside their tests.

Backend Go tests remain beside their implementation (`make backend-test`). Frontend
and NOA UI tests remain with their applications. Live integration and kernel
qualification drivers stay in `scripts/integration/` and are run explicitly;
passing this Python suite does not qualify a live CF/OXP deployment.

The backend keeps Go tests in their package, grouped into behavioral files such as
`context_test.go`, `reconciler_test.go` and `resources_test.go`. Related input cases
use table tests. Tests requiring external CF/PostgreSQL services remain in
`*_integration_test.go` with their existing opt-in environment settings.

The main-based Beads tests use real temporary Git repositories and the embedded Beads database.
Run `python3 -m unittest tests.tooling.test_beads_main_sync` with Beads 1.1.2 installed.
Database integration cases skip when `bd` is unavailable; snapshot-comparison tests still run.
The fixtures include an advertised legacy Dolt ref, pending task edits, failed bootstrap,
main advancing before export, stale relationships and Git hook guards.
