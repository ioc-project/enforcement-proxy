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
| Configure the proxy for your own MAS | [Onboard your agent](agent.md): prerequisites and configuration |
| Compare Envoy and OpenShell with controlled allow/block/outage tests | [Proxy qualification](#qualify-an-adapter) |
| Deploy on Kubernetes | [Helm guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/README.md) and [native NOA qualification](https://github.com/ioc-project/enforcement-proxy/blob/main/qualification/mini-kube/noa/README.md) |

## Configure the proxy

Follow [Onboard your agent](agent.md) for Envoy/OpenShell prerequisites, application
variables, activity metadata and proxy settings. Connect to the existing CF platform;
do not launch another managed platform just to add an adapter. Supply the complete
canonical identity artifact: the two IDs copied during CF's NOA quickstart are not
a complete proxy installation artifact.

The [Compose runtime](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md)
and [Kubernetes guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/operator.md)
own the deployment details. CF owns CE registration, association and selection;
see its [enforcement behavior](https://ioc-project.github.io/cognition-fabric/enforcement/#ask-for-a-disposition).

## Run the standalone NOA application

Use the [NOA example](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md)
with your existing platform. Install the CLI from the same revision and prepare
NOA's private `.env` with its model gateway and OTLP settings. Select the CFN and
engine for the bound workspace in `ioc.yaml`. The CLI can request association
with an online CE. Omit `ce` when the platform handles association. The CLI
does not provision CF, CFN, SCOPE or CE. For registration with local CF on Docker
Desktop, use the following commands.

```sh
cd demos/noa
export IOC_CF_MANAGEMENT_URL=http://127.0.0.1:9000
export IOC_CF_ENFORCEMENT_ADDRESS=host.docker.internal:9003
ioc-proxy-cli doctor
ioc-proxy-cli compatibility
ioc-proxy-cli plan
ioc-proxy-cli up
ioc-proxy-cli status
# Send a request to /ask on port 18830 and inspect the CF decisions.
ioc-proxy-cli down
```

## Qualify an adapter

### Docker qualification

The [isolated test harness](https://github.com/ioc-project/enforcement-proxy/blob/main/qualification/docker-compose/noa/README.md)
exercises platform bootstrap, audit evidence and outages. Its platform containers
and ports can overlap with the CF quickstart. Use a separate environment.

### Kubernetes qualification

Use the [native NOA guide](https://github.com/ioc-project/enforcement-proxy/blob/main/qualification/mini-kube/noa/README.md)
for cluster preparation, signing inputs, image/ABI qualification and port forwarding.
Keep `infra=mini-kube` explicit. Envoy's node guard and OpenShell's sandbox admission
have different prerequisites; a Docker pass does not qualify either native profile.

Keep the [dated validation evidence](https://github.com/ioc-project/enforcement-proxy/blob/main/qualification/mini-kube/noa/docs/validation.md)
with its tested revision and platform. Neither a demo nor a readiness check establishes
production qualification or universal bypass resistance.
