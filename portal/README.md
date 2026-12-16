<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Documentation portal

The public documentation site for IoC Enforcement Proxy, published to GitHub Pages at
<https://ioc-project.github.io/enforcement-proxy/>. It is a short, reader-facing summary:
how the proxy integrates with IoC, technical summaries for the Sidecar (Envoy/Kubernetes),
and OpenShell flavors, and how to continue from CF's canonical quickstart into
proxy configuration and qualification. CF owns introductory platform/NOA setup;
this portal does not duplicate those instructions.

The portal does not replace the repository documentation. Specifications, ADRs and component
READMEs remain the sources of truth, and portal pages link to them instead of restating detail.
When a source changes in a way that affects a summary here, update the portal page in the same
pull request.

## Build locally

```sh
make portal-install   # creates portal/.venv with the pinned Zensical release
make portal           # strict build into portal/site
make portal-serve     # live preview on http://127.0.0.1:8000/enforcement-proxy/
```

`portal/site/` is build output and is ignored by Git.
If port 8000 is occupied, use `make portal-serve PORTAL_ADDR=127.0.0.1:8001`.

## Layout

| Path | Content |
|---|---|
| `zensical.toml` | Site configuration and navigation |
| `docs/index.md` | Overview and entry points |
| `docs/integration.md` | CF/CFN contract, identity, failure posture, audit and trace context |
| `docs/flavors/` | Flavor comparison and Sidecar and OpenShell technical summaries |
| `docs/quickstart/noa.md` | CF quickstart link and proxy configuration/qualification |
| `docs/quickstart/python.md` | One-file Python onboarding, examples and verification |
| `docs/quickstart/agent.md` | Native Envoy and OpenShell onboarding |
| `docs/reference.md` | Links to specifications, ADRs and install guides |
| `docs/assets/`, `overrides/` | Shared IoC/Outshift template and enforcement-specific styles |

## Shared documentation template

The public portal uses the IoC/Outshift template from
[Cognition Fabric](https://ioc-project.github.io/cognition-fabric/) on the existing
Zensical toolchain. Its `classic` variant preserves Material's layout; there is no
generator migration or new build dependency.
The reference is [CF commit 1a1fcf7](https://github.com/ioc-project/cognition-fabric/tree/1a1fcf76b60cf3481e53702c5546774a760b2548):

- `overrides/partials/{header,source}.html` and the Outshift logo come from CF,
  with Zensical's search integration and accessible labels retained.
  Material's MIT notice is retained in [overrides/LICENSE](overrides/LICENSE).
- `docs/assets/ioc.css` adapts its common palette, typography, navigation, tables and
  controls. CF-only interactive diagrams and page styles are not copied.
- `docs/assets/portal.css` retains the proxy's aligned flavor cards and equal-width
  guarantees table. Existing pages, anchors and Mermaid diagrams remain in place.

Navigation uses Zensical's native expandable left tree, with the current page's
headings and subheadings integrated beneath its title (`toc.integrate`). There are
no horizontal section tabs or separate right-hand table of contents. Sections start
expanded on desktop and remain collapsible; mobile uses the native navigation drawer.
Keep `navigation.indexes` disabled: it is incompatible with the integrated table of
contents. The flavor comparison remains an explicit page in the tree.

There is no build dependency on another checkout. When upgrading the template, compare
the pinned CF overrides with Zensical's current templates and verify navigation, search,
diagrams and narrow-screen layouts. The logo remains a Cisco/Outshift brand asset.
Analytics, consent settings and dynamic GitHub statistics are deliberately not copied;
the repository/license link is static. The configured Inter and Roboto Mono web fonts
follow CF's typography; the generator handles their assets and the Mermaid runtime.

The separate CLI documentation under `cli/` continues to use Zensical; this change
does not affect the CLI package or runtime.

## Publication

The [`docs-portal`](../.github/workflows/docs-portal.yml) workflow builds the portal in strict
mode on pull requests that touch it and deploys `portal/site` to GitHub Pages on pushes to
`main`. The repository's Pages source must be set to **GitHub Actions**.
