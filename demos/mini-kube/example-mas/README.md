<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Example MAS on Minikube

A native Kubernetes developer guide with a coordinator, worker and real MCP
`normalize_text` tool. It starts CFN, management, the SCOPE API, event exporter and normalization worker,
collector/event exporter and the published `demo-ce`. The application uses the
genuine `ioa-observe-sdk==1.1.1`; it has no LLM or application-local policy.

A2A response enforcement defaults to `A2A_RESPONSE_ENABLED=false` until this
profile's policy and SDK output shape are migrated and qualified with the matching
Demo CE. An explicit `true` in an existing owner file still overrides that default.
Request enforcement remains enabled. The qualified SDK-output response profile is
[NOA Compose](../../docker-compose/noa/README.md).

Envoy uses A2A over HTTP. SHADi uses the same trusted sender pattern as NOA in the
proxy: application IPC → native SHADi sender/verifier → SLIM → receiver executor.
The A2A message format and Observe event names remain semantic message contracts;
they do not make SHADi's inter-agent transport HTTP. Experimental native MCP tool
calls also use the controller-managed SLIM hosts.

Experimental OpenShell uses the native Kubernetes operator from PR #380. Each
of the three declared owners runs in its own native sandbox; the source
Deployments stay stopped. The protected identity file, MAS_ID and typed agent/MCP
IDs remain identical across Envoy, SHADi and OpenShell. Adapter configuration,
gateway trust, sandbox policies, Service tunnels and activation are controller-owned.

## Setup

Prerequisites: Docker Desktop with enough RAM for a 10GiB Minikube profile and
several tens of GiB free for the full CF/SCOPE images and local build cache,
Minikube, kubectl, Helm, crane, registry access, and the dependencies in
[requirements.txt](requirements.txt). Copy the native owner environment:

```sh
cp demos/mini-kube/example-mas/config/.env.sample demos/mini-kube/example-mas/config/.env
chmod 600 demos/mini-kube/example-mas/config/.env
make demo name=example-mas adapter=envoy infra=mini-kube action=doctor \
  PYTHON=/absolute/path/to/venv/bin/python
make demo name=example-mas adapter=envoy infra=mini-kube bootstrap=yes action=up \
  PYTHON=/absolute/path/to/venv/bin/python
```

The isolated default profile is `ioc-example-mas`, with Calico, namespace
`ioc-example-mas-demo` and operator namespace `ioc-example-mas-operator`. Set
`EXAMPLE_K8S_PROFILE=ioc-example-mas-<session>` for another isolated profile.
Commands always select the explicit context and preserve your current kubectl
context. Existing namespaces/resources without this exact demo ownership are
rejected. The launcher never operates on the Docker stack.

This infrastructure owns its application sources, chart, environment, bootstrap,
verification and scripts. It does not import, mount or build from the Docker demo
or NOA demo. The public operator chart, image resolver and isolated ABI test driver
remain neutral repository components.

`bootstrap=yes` explicitly creates one MAS, two agents and a separate MCP server,
verifies the stored IDs, and saves canonical inputs plus a durable ownership
receipt under `.local/provisioning/<profile>`. It associates the actual demo CE,
which allows the two intended edges and blocks credential-bearing delegation from
real Observe A2A evidence. An ambiguous creation requires
`recover_mas_id=<exact-owned-id>`; retries never select a MAS by name.

Adapter/service image tags default to `latest`; the CF database uses the published
`0.2.0` release required by the CF deployment (its registry has no `latest` tag).
Native image references are resolved to immutable digests
before admission. `build=true` builds this application; `build=false` reuses it.
`images=local` selects the public local-development image policy. Envoy measures
its exact filter/Wasm/proxy ABI in a separate qualification phase, using the
pinned Go test container and cached public CF modules (`EXAMPLE_K8S_GO_MODULE_CACHE`
or `~/go/pkg/mod`). Qualification binaries never enter application images.
Kubernetes admission separately checks each actual Pod, generation and lease.

## Existing canonical identities

```sh
make demo name=example-mas adapter=envoy infra=mini-kube bootstrap=no action=up
cp demos/mini-kube/example-mas/config/identities.yaml demos/mini-kube/example-mas/config/identities.test.yaml
# Onboard the actual MAS/two agents/MCP in CFN and fill all returned IDs.
make demo name=example-mas adapter=envoy infra=mini-kube bootstrap=no action=attach \
  identity="$(pwd)/demos/mini-kube/example-mas/config/identities.test.yaml"
```

`bootstrap=no` starts the platform without creating records. `attach` accepts
only the complete default-workspace identity artifact, verifies typed membership
for those exact supplied IDs during explicit CE association, and publishes the
protected identity ConfigMap. The runtime never resolves identities through CFN
names, URLs or telemetry. Secrets remain Kubernetes Secrets and never enter Helm
values, canonical IDs, console output or committed examples.

All three adapters retain the same MAS and exact workload references. Switch with:

```sh
make demo name=example-mas adapter=shadi infra=mini-kube action=up
make demo name=example-mas infra=mini-kube action=verify
make demo name=example-mas adapter=envoy infra=mini-kube action=up
make demo name=example-mas adapter=openshell infra=mini-kube action=up
```

OpenShell requires a containerd profile with Kubernetes v1.35.1, node
`supplementalGroupsPolicy: Strict` support, and enforced Calico ingress/egress
policies. Create the compatible profile with
`make demo name=example-mas adapter=openshell infra=mini-kube action=cluster-up`.
Use that profile from the start when exercising all three adapters; an existing
Docker-runtime profile is rejected rather than converted in place. Set
`EXAMPLE_K8S_PROFILE=ioc-example-mas-openshell` in the protected owner environment
for an isolated compatible profile. Image staging handles containerd and Docker
using immutable digests, including cached CF/SCOPE images of another architecture.
The launcher installs the pinned Agent Sandbox v0.1.1 controller and measures CNI
deny/allow behavior before enabling native admission. These checks run during
explicit `up`/`attach`; `doctor` and `config` remain read-only.

The driver retires the old generation, drains its actual Pods, removes only
resources with matching owner UIDs, then stages the target integration while
applications are stopped. It remembers the owner selection only after fresh
runtime grants and physical identity projections activate. Switching is not
zero downtime.

## Names, traffic and validation

Names follow NOA's Compose/Kubernetes convention:

| Role | Docker container / Kubernetes Deployment |
|---|---|
| Coordinator | `ioc-scale-demo-example-mas-coordinator` |
| Worker | `ioc-scale-demo-example-mas-worker` |
| MCP | `ioc-scale-demo-example-mas-mcp` |
| Operator | `ioc-scale-demo-example-mas-enforcement-operator` |
| Event exporter | `ioc-scale-demo-example-mas-event-exporter` |

CFN and management retain their CF names. The SCOPE API Deployment is
`ioc-scale-scope-api`; its Service is `ioc-analytics-api`. Existing storage,
collector and normalization workloads retain their `ioc-scale-oxp-*` names
for migration compatibility. Initializer Jobs use the `scope-` prefix.
Kubernetes adds ReplicaSet and Pod suffixes automatically; Service DNS and
ServiceAccounts use logical role names. Istio/SHADi hosts are native sidecars;
their generated bindings and verifier resources remain operator-owned, as in NOA.
OpenShell uses separate native workload/supervisor Pods with upstream UUID names;
`action=execution-containers` reports their actual Pod names and immutable UIDs.
Their canonical identity is still the same declared source Deployment reference.

Envoy uses dedicated ServiceAccounts, Istio CNI, application UID/GID10001,
qualified proxy admission and protected MCP loopback ingress. SHADi uses native
private IPC and generated sender hosts/credentials/peers with UID/GID65532.
The example declares connections and canonical IDs; it contains no manual
Envoy route table or SHADi peer registry. These declared paths do not imply
universal containment or mediation of arbitrary protocols.

```sh
make demo name=example-mas infra=mini-kube action=verify
make demo name=example-mas infra=mini-kube action=port-forward
# Coordinator: http://127.0.0.1:18110/ask
# Management API/UI: http://127.0.0.1:19000 and http://127.0.0.1:19001
```

`verify` requires current admitted grants, sends real ALLOW/BLOCK requests,
checks independent worker/MCP execution counts and stable actual Pod/application
instances, and independently reads committed exact MAS/trace/member CFN audits.
OpenShell reads counters through its authenticated native CLI, retains physical
Pod/sandbox UIDs and requires committed middleware authorization variants plus
linked response observations on both allowed edges. A transport refusal, stale
registry, missing response, changed Pod or failure-posture denial cannot pass.
Evidence is ignored under `integration-results/example-mas-minikube-*`.
Rendering, unit tests and ready Pods are separate from live enforcement and
Observe/SCOPE qualification. Normalization and the business example require no
model or provider. Optional on-demand SCOPE API metrics can use provider credentials
from the protected environment. `EXAMPLE_K8S_ANALYSIS_WORKERS=false` omits only
normalization, which is enabled by default; the seven retired analysis workers
are not part of this stack.

Update the native owner identity artifact and rerun `attach` to publish its new
protected ConfigMap revision; the operator watches that configuration and native
Kubernetes lifecycle changes. It does not watch CFN registry deletions.

```sh
make demo name=example-mas infra=mini-kube action=status
make demo name=example-mas infra=mini-kube action=logs
make demo name=example-mas infra=mini-kube action=down
```

`down` retires application bindings and stops the three workloads while retaining
CF/SCOPE services, Secrets, PVCs and data. It does not delete the profile, prune
volumes or alter other demos. All Python lifecycle scripts are grouped under
[scripts](scripts/), with explicit onboarding in [bootstrap](bootstrap/).

The small application HTTP endpoints carry an A2A message envelope; this example
does not implement a complete A2A AgentCard/server or replace the upstream A2A SDK.
Its SLIM mode selects the native SHADi IPC path explicitly and refuses HTTP fallback.

## Alignment with PR #380

Main includes the native operator from PR #380. This example owns its OpenShell
templates, strict runtime/CNI qualification, immutable artifact staging, current
identity/registry checks, Service routing, adapter transitions and CFN verification.
The [2026-11-13 live campaign](validation.md) passed all three adapters with automatic
and external identities, plus watcher invalidation/recovery and real Observe/OXP
readback. Build the current operator locally when its image is not yet published;
use `images=local` for that campaign. Docker keeps its independent setup and
validation record.

## Native image preparation

Image recipes and selectors follow the shared [image catalogue](../../../deployments/images.md).
Envoy prepares `node-guard` and `envoy-runtime` with its filter/Wasm/operator images;
SHADi prepares `node-guard` with the existing verifier and host images. Provider
mediation uses the verifier image. OpenShell retains its middleware and native sandbox
images. The native guard is not installed in Docker Compose.

With native SHADi, the coordinator Service sends `POST /ask` to the trusted
ingress listener. The worker and MCP execution endpoints stay private. Application
readiness checks the local listener without opening a network connection, and
Observe sends OTLP to the collector through a trusted Unix-socket relay.

For Envoy/SHADi, fill the node guard public key, existing signing Secret, exact CNI
conflist and DNS IPs in [the environment sample](config/.env.sample). No signing keys
are generated by image preparation. Source builds/pulls and loading use the selected
image policy; activation still requires the immutable installation artifacts and
qualification evidence. Offline rendering does not qualify a live deployment.

### CF/SCOPE deployment migration

The managed stack uses the SCOPE CF integration API, event exporter and normalization
worker. Follow the [image selectors and migration notes](../../../docs/dependencies.md#scope-cognition-fabric-integration)
when upgrading an existing installation. Docker demos require CF #139; retain
existing persistent data and CE callback rules.
