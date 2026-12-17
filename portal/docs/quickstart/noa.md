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
| Add enforcement to existing services | [Onboard your MAS](agent.md): Docker Compose, OpenShell or Kubernetes |
| Connect several agents in one Python process | [Python with one YAML](python.md) |
| Compare Envoy and OpenShell with controlled allow/block/outage tests | [Proxy qualification](#qualify-an-adapter) |
| Deploy on Kubernetes | [Helm guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/README.md) and [native NOA qualification](https://github.com/ioc-project/enforcement-proxy/blob/main/qualification/mini-kube/noa/README.md) |

## Configure the proxy

Follow [Onboard your MAS](agent.md) to connect to the existing CF platform.
If you already registered NOA, use `mas.mode: existing` and map every agent,
MCP server and provider in `ioc.yaml`. The two IDs copied during CF's NOA
quickstart are not enough. The standalone example below uses a new registration.

The [Compose runtime](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md)
and [Kubernetes guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/operator.md)
own the deployment details. CF owns CE registration, association and selection;
see its [enforcement behavior](https://ioc-project.github.io/cognition-fabric/enforcement/#ask-for-a-disposition).

## Run the standalone NOA application

Use the [standalone example](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md)
with an existing platform. From the enforcement-proxy repository root in an
active virtual environment:

```sh
python3 -m pip install ./cli
cd demos/noa
cp -n .env.example .env
```

Set `OTLP_HTTP_ENDPOINT`, `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY` in
the private `.env`. Select the bound CFN and existing CE in
[ioc.yaml](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/noa/ioc.yaml).
The sample uses plaintext CF on an isolated development network. For Docker
Desktop with local CF:

```sh
export IOC_CF_MANAGEMENT_URL=http://127.0.0.1:9000
export IOC_CF_ENFORCEMENT_ADDRESS=host.docker.internal:9003
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli compatibility -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
```

Review the registration and CE association before starting:

```sh
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
```

Send a trip request through the sample's ingress. This can incur model charges.

```sh
curl -fsS http://127.0.0.1:18830/ask -H 'Content-Type: application/json' \
  -d '{"question":"Plan a trip from Celestia to Luminos.","thread_id":"trip-1","debugging":false}'
```

Check the MAS in CF's Audit Trail. When finished, retire the installation
and its managed ingress without stopping CF:

```sh
ioc-proxy-cli down -f ioc.yaml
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
