<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Integration qualification

The [standalone applications](../demos/README.md) use the public CLI with an existing CF.
These [Docker](docker-compose/README.md) and [Minikube](mini-kube/README.md) fixtures
instead exercise managed platform setup, outages, UI verification and native runtime
contracts in isolated environments. Their test drivers can provision and tear down
infrastructure. Use only the documented test environments. Dated reports apply to the
specified revisions. Keep existing private state with its original checkout and paths.

The private [fixture runner](runner.py) and [infrastructure resources](infra/)
live outside the CLI distribution. They handle staged test documents, workspace
binding and disposable service lifecycles. Portable applications use ordinary
external CF endpoints and never invoke these fixtures.

## Portable applications on Docker Desktop

Run [native_infra.py](native_infra.py) from the repository root to prepare disposable
development infrastructure. The [MAS onboarding files](../demos/README.md) remain
ordinary CLI v2 inputs. Each invocation needs a **new** directory outside the
checkout. Keep it private. The tool prints the command for removing the generated
profile or gateway. Save that command even if preparation fails.

Use Python 3.12 with PyYAML, Docker Desktop, curl and an existing CF with a
bound workspace, a reachable collector and the Template CE used in the examples.
The tools do not create a CF account, choose a model, deploy your application or
approve a proxy image. The CLI owns the enforcement lifecycle. Use
`ioc-proxy-cli up -f <file>`, `status` and `down` against the same file.

### OpenShell on Compose

Use a disposable development machine. The upstream OpenShell gateway mounts
the Docker socket, listens on port 18820 with mutual TLS, and uses 18821 for
health. Reserve port 15091 for middleware. Pull the pinned upstream images in
[the installation manifest](docker-compose/noa/openshell/upstream.json) and
the operator and middleware images before running. The defaults for the latter
two are the project's `latest` images. Use `--operator` and `--middleware` to
select locally available compatible versions.

```sh
export IOC_CF_ENFORCEMENT_ADDRESS=host.docker.internal:9003
export CF_NETWORK=your_cf_compose_network
state="$(mktemp -d)"
python3 qualification/native_infra.py "$state/gateway" gateway --network "$CF_NETWORK"
. "$state/gateway/gateway.env"
```

The helper generates the trust material and starts an inactive middleware
during gateway registration. It removes that middleware before handing the port
to the CLI. The six exported inputs reference the private files. Run only one
local OpenShell installation on these ports at a time. Use separate hosts for
model requests and OTLP. The inspected model endpoint must speak HTTP. When
connecting to a real HTTPS model provider, use an authenticated, application-owned
forwarder that validates the provider certificate and keeps upstream credentials
out of the sandbox.

### Kubernetes on a fresh Minikube profile

Use Minikube with the Docker driver, kubectl, Helm, OpenSSL with Ed25519 and
space for five CPUs and 9000 MB. Use a local, non-latest Linux image with
`python3` for the network tests. See [the pinned Istio chart options](mini-kube/README.md)
for offline chart selection. Other downloads still require network access.

```sh
state="$(mktemp -d)"
docker build -t ioc-probe:qa --target runtime demos/example-mas
python3 qualification/native_infra.py "$state/cluster" minikube --probe-image ioc-probe:qa
. "$state/cluster/cluster.env"
```

The command creates a fresh v1.35.1 cluster with a separate kubeconfig,
containerd and Calico. It prepares the CNI chain before installing Agent Sandbox
v0.1.1, Istio 1.30.2 and Istio CNI. It checks sandbox runtime support and tests
both directions of network policy with live allow and deny probes. It then creates
a new Ed25519 signing Secret in `ioc-qa-system` using standard input.
The private key is never written to the values file.

Use `runtime.operator_namespace: ioc-qa-system` for Envoy. Merge
`$state/cluster/guard-values.yaml` into your administrator-approved
`IOC_PROXY_VALUES_FILE`. This fragment supplies the public key, Secret name,
CNI filename and DNS addresses. Keep the [qualified image digests and release
bundle](../deployments/helm/ioc-enforcement-proxy/operator.md) for your target.
Your MAS needs its own Deployments, Services, application credentials and
reachable endpoints. For OpenShell, use the pinned images and enable the
sandbox and CNI flags only after preparation succeeds. Keep one owner of the
binding CRD when sharing a cluster. Run the printed teardown command after
`ioc-proxy-cli down` and delete private state once the environment is gone.

### Live matrix on 2026-12-17

All eight portable profiles reached Active and returned HTTP 200 on `POST /ask`
before retirement. Counts below come from Template CE findings grouped by
the eight registered MAS IDs. A separate gateway smoke test is excluded.

| Application | Compose Envoy | Compose OpenShell | Minikube Envoy | Minikube OpenShell |
| --- | ---: | ---: | ---: | ---: |
| Example MAS | 2 | 2 | 4 | 2 |
| NOA | 23 | 23 | 31 | 23 |

The 110 findings were ALLOW decisions. These counts describe this run, not
fixed expectations for future model tool calls. The CF, CE, MCP services and
NOA model were live. NOA used `azure/gpt-4o` on all four paths. OpenShell used
an authenticated HTTP receiver forwarding to the real HTTPS provider.
Envoy on Kubernetes used verified TLS origination. The workloads were prepared
separately from the CLI. The matrix exercised successful requests, not a new
denial or outage campaign. One Envoy specialist restarted automatically during
MCP startup. The Example MAS Envoy rollout was repeated after correcting the
installer race, and OpenShell Compose was retried after separating the model
and telemetry hosts. OpenShell remains experimental.
