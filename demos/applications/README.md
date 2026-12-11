<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Demo applications

`example-mas/` and `noa/` are the canonical application build contexts and tests.
Docker and Minikube consume the same context for each application; neither owns
a second copy. Applications remain independent of each other.

Example MAS honors `MCP_SERVER_HOST` and `MCP_SERVER_PORT` for Kubernetes's
protected MCP listener; Docker retains port 8000 defaults. NOA ingress honors
`NOA_MODERATOR_URL` and generated client TLS. `/live` is local; `/ready` checks
the moderator and can require an active network grant.

NOA's standalone Helm chart contains packaged copies of `ingress.py` and
`execution.py`. Regenerate them after changing canonical sources:

```sh
python3 scripts/demos/sync_application_assets.py
python3 scripts/demos/sync_application_assets.py --check
```

Application tests (with declared dependencies installed):

```sh
PYTHONPATH=demos/applications/example-mas python -m pytest demos/applications/example-mas/tests
PYTHONPATH=demos/applications/noa python -m unittest discover -s demos/applications/noa/tests
```
