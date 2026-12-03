<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Reference

This portal summarizes the repository. The documents below are the sources of truth;
when they differ from a summary here, they win.

## Specifications

| Specification | Covers |
|---|---|
| [Enforcement contract](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-contract.md) | `ioc.cf.enforcement.v1`, identity source, metadata registry, deadlines |
| [Enforcement rules](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-rules.md) | Applying dispositions, failure posture, transport lifecycle |
| [Traffic paths](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/traffic-paths.md) | What each adapter mediates and excludes |
| [OpenShell middleware](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/openshell-middleware.md) | Pinned upstream, authentication, selection and qualification |
| [SHADi sender authorization](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/shadi-verifier.md) | Experimental A2A sender gate, identities, activation and linked responses |
| [Native MCP host](https://github.com/ioc-project/enforcement-proxy/blob/main/crates/ioc-slim-mcp-host/README.md) | Experimental `tools/call` sender, pinned fork and migration requirements |
| [Automatic adapter setup](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/adapter-setup.md) | Canonical identities, Docker and Kubernetes reconciliation |
| [CFN audit persistence](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/audit-persistence-settings.md) | Direct append, volatile queue and loss semantics |
| [Request log](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/request-log.md) | Audit record fields, capture and privacy |
| [All specifications](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/README.md) | Full index, including SHADi, SLIM, MCP and tracing |

## Decisions

The [ADR index](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/README.md)
preserves the decision history. These shape the documented adapters and release scope:

| ADR | Decision |
|---|---|
| [0012](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0012-the-proxy-only-applies-it-never-decides-locally.md) | The proxy only applies; it never decides locally |
| [0013](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md) | Allow/block first; modify and inject deferred |
| [0020](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0020-fail-closed-is-the-default-posture.md) | Fail-closed is the default posture |
| [0021](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) | The mediation adapter is the only per-flavor component |
| [0036](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0036-cfn-enforcement-contract-v1.md) | CFN enforcement contract v1 |
| [0041](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0041-shadi-sender-verifier-replaces-slim-relay.md) | SHADi sender verifier replaces the middle SLIM relay; Envoy remains unchanged |
| [0044](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md) | Automatic adapter discovery and continuous reconciliation |
| [0045](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) | December releases Sidecar and OpenShell; SHADi follows |
| [0047](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0047-cfn-only-audit-without-proxy-persistence.md) | CFN-only audit without proxy persistence |

## Install and operate

| Guide | Use it for |
|---|---|
| [Setup CLI](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md) | `ioc-scaling init`, `doctor`, `plan`, `up` for your own MAS |
| [Helm chart](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/README.md) | Kubernetes installation controller and identity values |
| [Compose runtime](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md) | Docker Compose enrollment of a native application |
| [Image catalogue](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/images.md) | Published `ghcr.io/ioc-project/ioc-<component>` images |
| [Demos](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md) | NOA and Example MAS launchers and dated evidence |

## Related IoC projects

| Project | Relationship |
|---|---|
| [Cognition Fabric](https://github.com/ioc-project/cognition-fabric) | Owns the enforcement and audit contracts, CFN, management plane and Demo CE |
| [SCOPE](https://ioc-project.github.io/scope/) | Observability and trajectories that CEs read for context |
| [Internet of Cognition](https://ioc-project.github.io/) | Project home and architecture overview |

## Build this portal

```sh
make portal        # strict build into portal/site
make portal-serve  # live preview on http://127.0.0.1:8000
```

The `docs-portal` workflow builds the portal on every pull request that touches it and
publishes it to GitHub Pages from `main`.
