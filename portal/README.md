<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Documentation portal

The public documentation site for IoC Enforcement Proxy, published to GitHub Pages at
<https://ioc-project.github.io/enforcement-proxy/>. It is a short, reader-facing summary:
how the proxy integrates with IoC, technical specifications for the Sidecar (Envoy/Kubernetes)
and OpenShell flavors, and a quick start for the NOA demo.

The portal does not replace the repository documentation. Specifications, ADRs and component
READMEs remain the sources of truth, and portal pages link to them instead of restating detail.
When a source changes in a way that affects a summary here, update the portal page in the same
pull request.

## Build locally

```sh
make portal-install   # creates portal/.venv with the pinned Zensical release
make portal           # strict build into portal/site
make portal-serve     # live preview on http://127.0.0.1:8000
```

`portal/site/` is build output and is ignored by Git.

## Layout

| Path | Content |
|---|---|
| `zensical.toml` | Site configuration and navigation |
| `docs/index.md` | Overview and entry points |
| `docs/integration.md` | CF/CFN contract, identity, failure posture, audit and trace context |
| `docs/flavors/` | Flavor comparison and the Sidecar and OpenShell technical specifications |
| `docs/quickstart/noa.md` | NOA demo quick start for Docker Compose and Minikube |
| `docs/reference.md` | Links to specifications, ADRs and install guides |
| `docs/assets/`, `overrides/` | Theme, shared with the CLI documentation styling |

## Publication

The [`docs-portal`](../.github/workflows/docs-portal.yml) workflow builds the portal in strict
mode on pull requests that touch it and deploys `portal/site` to GitHub Pages on pushes to
`main`. The repository's Pages source must be set to **GitHub Actions**.
