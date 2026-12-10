<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Start with Cognition Fabric

Use the **Cognition Fabric quickstart** for your first end-to-end run. It owns the
prerequisites, platform configuration, NOA onboarding, first request and audit UI walkthrough.
You do not need an Enforcement Proxy checkout for that workflow.

[Run CF and NOA](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/){ .md-button .md-button--primary }

The CF sample already uses the Envoy enforcement runtime. A successful request and
its audit trail demonstrate the integration; they do not replace the proxy's
adapter-specific qualification tests.

## Choose your next step

| Goal | Continue here |
|---|---|
| Understand CF decisions and inspect a first mediated interaction | [CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/) |
| Configure the proxy for your own MAS | [Setup CLI](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md), then [proxy configuration](#configure-the-proxy) |
| Compare Envoy and OpenShell with controlled allow/block/outage tests | [Proxy qualification](#qualify-an-adapter) |
| Deploy on Kubernetes | [Helm guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/README.md) and [native NOA qualification](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/README.md) |

## Configure the proxy

For an existing MAS, use the [setup CLI](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md)
with its native Compose files or Kubernetes workloads. Connect it to the existing CF
platform; do not launch another managed platform just to add an adapter.

1. Choose [Envoy or OpenShell](../flavors/index.md) for the traffic and runtime you need.
2. Supply the complete canonical MAS, agent, MCP and provider identity artifact.
   Display names and URLs are not identity joins. The two IDs copied during CF's NOA
   quickstart are not a complete proxy installation artifact.
3. Configure [CFN connectivity and trust](../integration.md#connecting-to-cfn),
   [failure posture and deadlines](../integration.md#failure-posture-and-deadlines),
   and [audit capture limits](../integration.md#audit-evidence).
4. Run the CLI's `doctor` and `plan`, review the generated installation, then `up`.
   Readiness alone is not enforcement qualification.

The [Compose runtime](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md)
and [Kubernetes guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/operator.md)
own the deployment details. CF owns CE registration, association and selection;
see its [enforcement behavior](https://ioc-project.github.io/cognition-fabric/enforcement/#ask-for-a-disposition).

## Qualify an adapter

This repository retains a **developer qualification harness**, separate from CF's
introductory sample. Both use NOA business logic, but they have different launchers,
application topology, identities and CE configuration.

!!! warning "Do not run both workflows simultaneously"
    The proxy qualification harness is intended for development and testing. It
    shares containers and ports with CF's quickstart. See the
    [developer guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/README.md#switch-demo-workflows)
    for switching instructions.

| | CF quickstart | Proxy qualification harness |
|---|---|---|
| Run from | `cognition-fabric` | `enforcement-proxy` |
| Launcher | `task run:full-mas` | `make demo name=noa ...` |
| Default client | HTTP API on `8125` | Trip-planner UI on `18090`, API on `18095` |
| Policy | Template CE; allow by default | Demo CE with harness-owned rules and exact identity bindings |
| Purpose | Onboard a MAS and follow a mediated interaction | Verify adapter effects, evidence, isolation and failure behavior |

Do not point `make demo ... action=verify` at the CF quickstart or copy its
`.local/` state into the proxy harness. The proxy demo includes a separate `noa`
caller and its own provisioning receipt. Its default bootstrap creates its own MAS;
adopting an existing MAS requires the full matching topology and identity artifact.

### Docker qualification

Follow the
[Docker NOA guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/README.md)
for prerequisites, the sibling CF checkout, protected environment and image setup.
It owns the proxy-specific overlay, `CACHE_ENABLED=false` requirement, identity
bootstrap and verification commands. It does not replace CF's platform documentation.

From the configured proxy checkout, the Envoy sequence is:

```sh
make demo name=noa adapter=envoy infra=docker action=doctor
make demo name=noa adapter=envoy infra=docker
make demo name=noa adapter=envoy infra=docker action=verify
```

Envoy verification checks real A2A/MCP/model calls, persisted CFN audit records,
sensitive-data denial and controlled outages, with independent execution evidence
where the driver provides it. Inspect reported skips: a model refusing to delegate
a sensitive prompt is not evidence of a proxy block. Results are written under
`integration-results/noa/`.

For OpenShell, follow the [OpenShell profile](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/openshell/README.md#verification).
It requires a compatible sandbox kernel; full verification additionally requires
an independent model receiver counter and explicit outage-test consent. Replacing
`adapter=envoy` with `adapter=openshell` does not satisfy those prerequisites.

### Kubernetes qualification

Use the [native NOA guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/README.md)
for cluster preparation, signing inputs, image/ABI qualification and port forwarding.
Keep `infra=mini-kube` explicit. Envoy's node guard and OpenShell's sandbox admission
have different prerequisites; a Docker pass does not qualify either native profile.

Keep the [dated validation evidence](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/docs/validation.md)
with its tested revision and platform. Neither a demo nor a readiness check establishes
production qualification or universal bypass resistance.
