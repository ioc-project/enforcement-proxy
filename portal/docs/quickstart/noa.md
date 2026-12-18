<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Start with Cognition Fabric

Choose one starting point. For a managed Docker Desktop stack or an existing
CF, follow the [standalone NOA steps](#run-the-standalone-noa-application).
For the CF project's own sample and a guided audit UI walkthrough, use the
**Cognition Fabric quickstart**. That sample runs without a proxy checkout.

[Run CF and NOA](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/){ .md-button .md-button--primary }

The CF sample already uses the Envoy enforcement runtime. A successful request and
its audit trail demonstrate the integration; they do not replace the proxy's
adapter-specific qualification tests.

## Choose your next step

| Goal | Continue here |
|---|---|
| Start CF, SCOPE, the Template CE and NOA from one `ioc.yaml` | [Compose with the v2 CLI](#run-the-standalone-noa-application) |
| Understand CF decisions and inspect a first mediated interaction | [CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/) |
| Configure the proxy for your own MAS | [Onboard your agent](agent.md): prerequisites and configuration |
| Compare Envoy and OpenShell with controlled allow/block/outage tests | [Proxy qualification](#qualify-an-adapter) |
| Deploy on Kubernetes | [Helm guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/README.md) and [native NOA qualification](https://github.com/ioc-project/enforcement-proxy/blob/main/qualification/mini-kube/noa/README.md) |

## Configure the proxy

If you completed the CF quickstart, reuse its platform with
[external CF](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#use-an-existing-cf).
Use registration only for a new MAS. For an existing MAS, supply its complete
set of canonical identities, including every agent, tool and model provider.
See [Onboard your agent](agent.md) for the Envoy and OpenShell prerequisites.

The [Compose runtime](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md)
and [Kubernetes guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/operator.md)
own the deployment details. CF owns CE registration, association and selection;
see its [enforcement behavior](https://ioc-project.github.io/cognition-fabric/enforcement/#ask-for-a-disposition).

## Run the standalone NOA application

Use the [NOA example](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md)
on Docker Desktop. From the repository root, install this revision in an
active virtual environment and prepare the application settings.

```sh
python3 -m pip install ./cli
cd demos/noa
test -f .env || cp .env.example .env
chmod 600 .env
```

Set `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY` in `.env`. The provider
may charge for model calls. The default v2 YAML starts CF, CFN, SCOPE, the
allow-all Template CE, NOA and Envoy. Use an isolated development host with
the [local ports](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#prerequisites)
free. For a running CF, [switch to external mode](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#use-an-existing-cf)
**before** the first `up`.

```sh
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
curl -fsS http://127.0.0.1:18830/ask -H 'Content-Type: application/json' \
  -d '{"question":"Plan a trip from Celestia to Luminos.","thread_id":"trip-1","debugging":false}'
```

Match the response's `session_id` in SCOPE and check the MAS, caller, target
and decision in CFN audit. See [verification commands](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#verify-enforcement).
For a managed installation, the CF UI is at <http://localhost:9001> and
`.ioc-proxy-cli/noa/platform.env` holds the generated administrator password.

```sh
ioc-proxy-cli down -f ioc.yaml
# Managed CF only
ioc-proxy-cli platform-stop -f ioc.yaml
```

Preserve `.ioc-proxy-cli/` and the Docker volumes to restart.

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
