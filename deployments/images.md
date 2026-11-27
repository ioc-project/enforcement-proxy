<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Image selection

This page describes the repository's demo and direct runtime launchers. The
[setup CLI](../cli/README.md) uses published images or
previously acquired local images; `proxy.images: local` does not build them.
Repository demo `images=local` commands below can build from source.

The NOA demo, local runtime Compose and Minikube use the same image-selection policy. Shell launchers use
`scripts/lib/enforcement-images.sh`; the backend re-reads standalone installation policy natively. Demos and Minikube use `images=local|pull`; the standalone runtime uses the
protected installation env's `RUNTIME_IMAGES=local|pull`:

```sh
make demo name=noa images=local
make dev action=up # RUNTIME_IMAGES=local in the installation env
make minikube-run images=local KUBERNETES_VALUES=/absolute/path/installation.yaml

make demo name=noa images=pull
make dev action=up # RUNTIME_IMAGES=pull in the installation env
make minikube-run images=pull KUBERNETES_VALUES=/absolute/path/installation.yaml
```

The direct Minikube helper takes adapter selection from `operator.identities` in
`KUBERNETES_VALUES`; `adapter=` is a demo selector and does not select its adapter.

`local` is the default for NOA and direct deployment launchers; Example MAS defaults
to `pull`. With local building enabled, the launchers build the selected enforcement
adapter and controller images at `dev`.
They never publish these builds. `build=false` reuses existing local images;
Minikube still loads them from the host into its selected profile. Builds use public CF module resolution without Vault credentials. The pinned
[CF #135 revision](../docs/specs/enforcement-contract.md#repository-transfer-and-go-module-adoption)
is merged and publicly retrievable; no private-module token is required.

`pull` downloads the selected published enforcement images before starting the runtime or loading
images into Minikube. It does not build enforcement images or require the Go module build token.
Docker must already have access to the selected registry. A failed acquisition stops the operation;
there is no fallback to a cached image or local build. The mode still pulls with `build=false`.
Enforcement services default to `never`/`Never` for implicit pulls after preparation, including
`latest`, so startup uses the images just prepared. Explicit Minikube values may override that policy.
The runtime Compose launcher prepares selected component images before starting the canonical
controller. The controller resolves actual image IDs, stages immutable generations and coordinates
the affected workloads and adapter before qualification. It preserves application data.

NOA's unpublished demo UI and application runtime wrappers still build locally in either mode.
There, `build=false` reuses these local images. Envoy setup is owned by the canonical controller;
there is no separate demo Envoy setup helper. CF, OXP, the MAS and Envoy retain
their own upstream image settings and are outside this enforcement image selector.

## Registry, tags and complete references

Published proxy images use `ENFORCEMENT_REGISTRY` (default `ghcr.io/ioc-project`) and
per-service tags (default `latest`). The legacy `CF_REGISTRY` override is honored when
`ENFORCEMENT_REGISTRY` is unset. Set the latter explicitly when CF and proxy images
use different registries. CF/OXP images retain their own selectors. Local tags default to `dev`.
The native controller applies the same precedence when it rereads the protected
installation environment. Removing a registry override clears its previously resolved
or inherited value and selects the current fallback; complete image references remain
authoritative.

CF #135 moves CF image publishing to `ghcr.io/ioc-project`; the bundled platform
uses that registry with default `latest` tags published by the upstream main workflow. SCOPE (formerly OXP)
uses its CF integration API/exporter images and normalization worker by default; see the
[upstream integration selectors and release prerequisites](../docs/dependencies.md#scope-cognition-fabric-integration).
Changing `ENFORCEMENT_REGISTRY` does not migrate those external services or workers.

| Component | Tag selector | Complete image override | Local repository | Published repository under `ENFORCEMENT_REGISTRY` |
|---|---|---|---|---|
| Envoy Go filter | `ENFORCEMENT_SIDECAR_TAG` | `SIDECAR_IMAGE` | `ioc-enforcement-sidecar` | `ioc-sidecar` |
| Traceparent Wasm | `ENFORCEMENT_WASM_TAG` | `TRACEPARENT_WASM_IMAGE` | `ioc-enforcement-traceparent` | `ioc-wasm` |
| Docker native controller | `ENFORCEMENT_OPERATOR_TAG` | `OPERATOR_DOCKER_IMAGE` | `ioc-operator-docker` | `ioc-operator-docker` |
| Helm / Minikube operator | `ENFORCEMENT_OPERATOR_TAG` | `OPERATOR_IMAGE` | `ioc-operator` | `ioc-operator` |
| SHADi verifier | `ENFORCEMENT_SHADI_TAG` | `SHADI_VERIFIER_IMAGE` | `ioc-enforcement-shadi-verifier` | `ioc-shadi-verifier` |
| OpenShell middleware | `ENFORCEMENT_OPENSHELL_TAG` | `OPENSHELL_MIDDLEWARE_IMAGE` | `ioc-enforcement-openshell-middleware` | `ioc-openshell-middleware` |
| SHADi host | `ENFORCEMENT_SHADI_HOST_TAG` | `SHADI_HOST_IMAGE` | `ioc-enforcement-shadi-host` | `ioc-shadi-host` |
| Native MCP host | `ENFORCEMENT_SLIM_MCP_HOST_TAG` | `SLIM_MCP_HOST_IMAGE` | `ioc-enforcement-slim-mcp-host` | `ioc-slim-mcp-host` |
| Kubernetes node guard | `ENFORCEMENT_NODE_GUARD_TAG` | `NODE_GUARD_IMAGE` | `ioc-node-guard` | `ioc-node-guard` |
| Envoy runtime (Istio) | `ENFORCEMENT_ENVOY_RUNTIME_TAG` | `ENVOY_RUNTIME_IMAGE` | `ioc-enforcement-envoy-runtime` | `ioc-envoy-runtime` |
| MCP ingress guard (NOA Envoy/SHADi; optional standalone boundary) | `ENFORCEMENT_MCP_GUARD_TAG` | `MCP_GUARD_IMAGE` | `ioc-mcp-ingress-guard` | `ioc-mcp-ingress-guard` |

### Published repository migration

All 11 proxy-owned images use `ghcr.io/ioc-project/ioc-<component>`, replacing
`ghcr.io/ioc-project/ioc-scaling-enforcement-proxy-<component>`. The table above
is the complete catalogue. CI publication, immutable release promotion, Helm,
the CLI and demo/runtime pull defaults use these same repositories. Local build
names remain those in the table; component IDs and environment selectors are unchanged.
CF, SCOPE, NVIDIA, Istio and other external image repositories are unchanged.

[PR #404](https://github.com/ioc-project/enforcement-proxy/pull/404) merged on
2026-11-26 at `c98680b4c957dcd126b9516ccb5cdaa024261483`. Its successful
[main publication](https://github.com/ioc-project/enforcement-proxy/actions/runs/45813925065)
published all 11 images for AMD64 and ARM64 with tag `2026-11-26-c98680b`, the
full `sha-c98680b4c957dcd126b9516ccb5cdaa024261483` tag and `latest`.
Registry verification confirmed those tags referenced the same per-image manifest
at publication; `latest` can advance with later releases.
The digest-pinned Helm chart was published at
`oci://ghcr.io/ioc-project/charts/ioc-enforcement-proxy`, version
`0.1.0-20261126.c98680b`, with digest
`sha256:f636953c0ad67f8d1a31fc7f5893787cc43a45085d80de9e1198601dee7a8012`.
The chart's release manifest and applicable image digests matched the published images.

After that verification, all 11 old `ioc-scaling-enforcement-proxy-*` packages
were deleted and their absence verified. Historical tags were not copied to the
new repositories; old remote references are no longer available. As verified on
2026-11-27, the new proxy image packages and Helm chart remain private and require
authorized registry access. Publication does not imply public access or a live
CF/SCOPE deployment qualification; existing installations were not modified.

For a pinned upgrade, use a tag/digest actually published under the new name. Update
explicit image references in owner `.env`, Helm values, qualification bundles and
registry allow-lists; complete overrides deliberately continue to take precedence.
Update mirror copies and access permissions when using a private registry.

The native Envoy component is named `envoy-runtime` (formerly `protected-proxy`). When upgrading,
use `ENVOY_RUNTIME_IMAGE`, `ENFORCEMENT_ENVOY_RUNTIME_TAG`, Helm `images.envoyRuntime`,
and `make envoy-runtime-image`; update any corresponding overrides in existing environment
or values files. NOA's scoped override is `NOA_K8S_ENVOY_RUNTIME_IMAGE`. Its published
repository is now `ioc-envoy-runtime`. The Istio base, startup supervision and
node-guard contract are unchanged.

A complete image override takes precedence over registry/tag selectors, including when it contains
a digest. Digest-pinned references can be pulled or reused; they cannot be Docker build tags.
Existing NOA `DEMO_*_IMAGE` aliases remain supported, with the complete overrides above taking priority.

The old runtime `ioc-sidecar-core:dev`/`ioc-traceparent-wasm:dev` and Minikube `ioc-composed-*:integration`
defaults are replaced by the shared local repositories in this table. Rebuild once, or explicitly
select an existing image with its complete image override or Minikube values.
Existing `.env` files with complete image assignments keep those assignments as overrides, even in pull mode;
remove them when registry/tag selectors should choose the image instead.
This includes older demo files that assign `SLIM_MCP_HOST_IMAGE` to the local `dev` image.
The NOA SHADi profile builds or pulls the native MCP host once for its sender and receiver services.
It is also used by the NOA Minikube demo. Canonical Docker and Kubernetes controllers
generate native MCP hosts for supported declared SHADi integrations.

The NOA Envoy and SHADi profiles acquire the MCP ingress guard through this resolver.
OpenShell uses its native sandbox isolation instead.
`images=local` builds it; `images=pull` downloads the selected published reference,
including with `build=false`, and never silently builds it. Standalone deployments
include it only when their optional boundary is enabled. Native CI builds and runs
the isolated kernel qualification on amd64 and arm64. The existing trusted main
publication job publishes version, commit and `latest` tags with provenance and an
SBOM, then pins the guard digest in the Helm release manifest. A newly added image
is available remotely only after that workflow publishes successfully.

## Settings and precedence

Settings are literal values; the launchers never execute `.env` files. Shell settings override the
corresponding file values. Quoted values, inline comments, CRLF and repeated keys are supported.
The last assignment wins; an empty file assignment clears an earlier file's value.

| Launcher | Persistent mode | Settings files, lowest to highest precedence |
|---|---|---|
| NOA | `DEMO_IMAGES` | CF deployment `.env`, then demo `.env` |
| NOA Minikube demo | `DEMO_IMAGES` | Native `demos/mini-kube/noa/config/.env`, or the file selected by `NOA_K8S_LLM_ENV`; explicit shell settings take precedence |
| Runtime Compose | `RUNTIME_IMAGES` | `RUNTIME_ENV` (default `deployments/compose/enforcement-proxy-runtime/integration.env`) |
| Minikube | `KUBERNETES_IMAGES` | `KUBERNETES_ENV` (default optional `deployments/local/minikube/.env`) |

For demos and Minikube, Make `images=` overrides the persistent mode. The standalone
runtime takes image mode, registry, tags and complete references only from its
protected installation env; inherited derived image values cannot shadow edits. For the demo's local builds, tags come
only from the shell or demo `.env`; published CF `.env` pins do not relabel local builds. `ENFORCEMENT_REGISTRY`
only selects repositories in pull mode. Direct runtime-script users select `DEV_BUILD=true|false`;
the public `make dev` forwards `build=true|false` (default `false`); select `build=true`
to build local images. Adapter selection comes from
the protected installation env, without a parallel adapter or runtime flavor selector.

The NOA Minikube demo retains cached Go modules for Envoy ABI fixture compilation,
even with `images=pull`; the selected plugin is extracted from its image, not rebuilt.
Its SHADi application wrapper is built for `linux/amd64`, matching the published MAS.

```sh
ENFORCEMENT_OPERATOR_TAG=<published-tag> make minikube-run images=pull KUBERNETES_VALUES=/path/to/installation.yaml
KUBERNETES_ENV=/path/to/cognition-fabric/.env make minikube-image-refs images=pull KUBERNETES_VALUES=/path/to/installation.yaml
make minikube-run images=pull KUBERNETES_VALUES=/path/to/overrides.yaml
```

The standalone Minikube installer applies local operator values, resolved image settings,
the reachable CF address and finally `KUBERNETES_VALUES`. That final file controls the installation
and canonical identity inputs. The helper reads image references from rendered Helm Deployments
and explicit generated SHADi/guard image fields in the operator runtime ConfigMap; build, pull,
load and deployment use the same references, including partial overrides.
SHADi requires qualified digest references in `operator.runtime.SHADI_HOST_IMAGE`,
`SHADI_MCP_HOST_IMAGE` and `SHADI_VERIFIER_IMAGE`; use `images=pull build=false` or pre-acquire those
exact digests in the node engine. Envoy's external qualified release bundle is supplied separately;
its native artifacts must already be available or pullable under the bundle's policy. The offline
image helper does not read that external cluster ConfigMap.
Disabled components are not built or loaded. Enabling `operator.enabled` in final
values includes `operator.image` in this same build/pull/load/refresh pipeline;
the image remains omitted when the option is off. When OpenShell is enabled, its client,
middleware, gateway, sandbox and supervisor runtime images use the same pull/load pipeline.
The node guard DaemonSet image is included when rendered, with a conflict check against
`operator.runtime.IOC_NODE_GUARD_IMAGE`. Its immutable reference can come from `nodeGuard.image`
or the release's `images.nodeGuard` entry.
`make minikube-image-refs` inspects these references without building, pulling, loading
or deploying anything. It can query the selected Minikube profile to resolve the host CF
address; set `KUBERNETES_CF_ADDRESS` explicitly to avoid that probe.
`minikube-deploy images=pull` acquires and
loads the images before Helm installation; local deploy assumes the images were already loaded.
The helper verifies that imported tags are present before deploying. On Docker-runtime Minikube,
digest-pinned references are pulled directly into the node's Docker engine using the host Docker CLI
and its registry authentication. This preserves the exact digest; Docker archive imports lose it.
This step installs no registry credential files or registry Secrets. `images=local` reuses pinned
references already present in that engine and fails if they are missing; use `images=pull` to acquire them. Digest preparation
requires Minikube's Docker engine to be reachable through `minikube docker-env`.
After loading and installing, the helper restarts the release's enforcement Deployments and node guard DaemonSet so a fresh
build or pull at the same `dev`/`latest` tag reaches running pods. Only the exact rendered enforcement
Deployment/DaemonSet names are restarted.
Local `minikube-deploy` without an image preparation step retains Helm's normal selective rollout behavior.

## Production Helm and releases

Public-module CI runs Go, image, ABI and integration checks on trusted branches.
Publication requires all qualification jobs to succeed. Main pushes publish all 11
images for AMD64 and ARM64 to `ghcr.io/ioc-project` and advance `latest`; an explicitly
opted-in manual run publishes commit/date tags without changing `latest`.
See [CI availability](../scripts/README.md#ci-availability).

The chart under `helm/ioc-enforcement-proxy` keeps published GHCR `latest` source defaults and its
TLS/security requirements. Native Helm users select repository/tag through Helm values; Helm does
not read the launchers' environment selectors. OCI release preparation still pins the release tag
and returned image digests. Local Minikube values and resolver-generated files stay outside the
packaged chart. Disposable integration fixtures also keep their own test image names and tags.

## Adapter recipes by infrastructure

All first-party product Dockerfiles live in `deployments/docker/`. Native CI builds
`node-guard` and `envoy-runtime` for amd64/arm64 and publishes them through the same
OCI archive, provenance and release catalogue as the other product images. This is
packaging coverage; it does not certify an installation or bypass containment.

| Adapter | Docker Compose | Kubernetes / Minikube |
|---|---|---|
| Envoy | Existing Envoy, Go/Wasm installers and Docker controller | Operator, Go/Wasm installers, MCP guard, node guard and protected Istio proxy |
| SHADi | Existing verifier, native hosts and Docker controller | Operator, verifier, native hosts and node guard |
| OpenShell | Existing middleware and Docker controller with authenticated gateway | Operator/client, middleware and configured upstream gateway/sandbox/supervisor |

The native SHADi provider mediator is a mode of the existing verifier image; it does
not introduce another image. The node guard installs a Kubernetes CNI chain and is
not a Compose service. The `envoy-runtime` image wraps Istio's pilot-agent and is specific
to the native Envoy deployment; Compose keeps its existing Envoy image.

Both Minikube demos acquire the selected native images before deployment and pass
loaded immutable references to the operator and node guard. Signing authority, the
existing Secret and exact CNI conflist remain explicit installation inputs in the
demo environment samples. The guard is selected for Envoy/SHADi only. Envoy still
requires a matching qualification record; image publication is not qualification.
