<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Example MAS on Minikube

Use the [application YAML](ioc.yaml) with the [CLI and editable launcher](../../README.md#single-file-onboarding).
After preparing this demo's environment and prerequisites, run
`ioc-proxy-cli up -f demos/mini-kube/example-mas/ioc.yaml` from the repository root.
Use the same file with `plan`, `doctor`, `status` and `down`. Keep private
state and receipts under `.local/`. Use `ioc-proxy-cli app verify` with the same file for scenario verification.

A native Kubernetes developer guide with a coordinator, worker and real MCP
`normalize_text` tool. It starts CFN, management, the SCOPE API, event exporter and normalization worker,
collector/event exporter and the published `demo-ce`. The application uses the
genuine `ioa-observe-sdk==1.1.1`; it has no LLM or application-local policy.

A2A response enforcement defaults to `A2A_RESPONSE_ENABLED=false` until this
profile's policy and SDK output shape are migrated and qualified with the matching
Demo CE. An explicit `true` in an existing owner file still overrides that default.
Request enforcement remains enabled. The qualified SDK-output response profile is
[NOA Compose](../../docker-compose/noa/README.md).
When opting in with Envoy, set `A2A_RESPONSE_HOLD_TIMEOUT` and
`A2A_RESPONSE_MAX_CONCURRENT` in the owner environment to override the runtime
defaults of 5 seconds and 32 simultaneous held responses.

Envoy and OpenShell use native HTTP A2A and MCP connections. Retired adapters
and transports are rejected explicitly; there is no fallback.

Experimental OpenShell uses the native Kubernetes operator from PR #380. Each
of the three declared owners runs in its own native sandbox; the source
Deployments stay stopped. The protected identity file, MAS_ID and typed agent/MCP
IDs remain identical across Envoy and OpenShell. Adapter configuration,
gateway trust, sandbox policies, Service tunnels and activation are controller-owned.

## Setup

Install the setup package into the Python environment used by `PYTHON` before
running the demo. From the repository root, the development workflow is:

```sh
python3 -m venv .venv
. .venv/bin/activate
export PYTHON="$PWD/.venv/bin/python"
"$PYTHON" -m pip install -r demos/mini-kube/example-mas/requirements.txt -e ./cli -e ./demos
```

Install a built wheel instead for package qualification. The launcher invokes
that installed package without a source-import fallback.

Workspace binding, canonical registration, CE association, proxy enrollment,
status and retirement use `ioc-proxy-cli`. The CLI applies the demo-owned shared
CF/SCOPE/CE and application Helm release without changing its names or persistent
data. Native image preparation, initialization waits, application activation and
scenario verification remain demo-owned. Enrollment leaves activation pending until
the demo verifies prepared
templates (or admitted OpenShell sandboxes), activates its application, and checks
current grants. CLI receipts are scoped to `.local/ioc-proxy-cli/<profile>/`.

`register-ce` requires an existing canonical identity. It prepares that identity's
CE policy and MAS file through scoped CLI updates, checks the existing Helm
ownership and resource versions, then starts and associates the CE. Application
replicas and templates remain under their existing lifecycle; no MAS is created
by this action. This also supports a platform first started with `mas.mode: existing`.

Existing proxy releases without CLI installation receipts require an explicit
migration. Preserve their `identities.json`, provisioning receipts, platform and
PVCs; do not fabricate a receipt or delete the protected source to bypass ownership.
A fresh isolated `EXAMPLE_K8S_PROFILE=ioc-example-mas-<name>` can attach the same
owner identity using `mas.mode: existing DEMO_IDENTITY_FILE=/absolute/identities.json` when it is
connected to the registered platform. Platform attachment remains an owner task.
Updating an existing profile requires owner-verified receipt migration, which is
not yet automated. Recover incomplete legacy registration using the original
bootstrap provisioner and the exact recorded MAS ID before attaching; never
register a replacement to work around an ambiguous creation. New CLI registrations
retain `management-state/registration.json` and accept `DEMO_RECOVER_MAS_ID` for
exact recovery after a lost creation response. Mutating commands for the same
profile hold a nonblocking operation lock through final application verification;
another run fails with a retry instruction while read-only inspection remains available.

Prerequisites: Docker Desktop with enough RAM for a 10GiB Minikube profile and
several tens of GiB free for the full CF/SCOPE images and local build cache,
Minikube, kubectl, Helm, crane, registry access, and the dependencies in
[requirements.txt](requirements.txt). Copy the native owner environment:

```sh
cp demos/mini-kube/example-mas/config/.env.sample demos/mini-kube/example-mas/config/.env
chmod 600 demos/mini-kube/example-mas/config/.env
ioc-proxy-cli doctor -f demos/mini-kube/example-mas/ioc.yaml
ioc-proxy-cli up -f demos/mini-kube/example-mas/ioc.yaml
```

The isolated default profile is `ioc-example-mas`, with Calico, namespace
`ioc-example-mas-demo` and operator namespace `ioc-example-mas-operator`. Set
`EXAMPLE_K8S_PROFILE=ioc-example-mas-<session>` for another isolated profile.
Commands always select the explicit context and preserve your current kubectl
context. Existing namespaces/resources without this exact demo ownership are
rejected. The launcher never operates on the Docker stack.

This infrastructure owns its chart, environment, bootstrap, verification and
scripts. Docker and Minikube build the same canonical application from
[`../../applications/example-mas`](../../applications/example-mas). Neither imports
another demo's application. The public operator chart, image resolver and isolated ABI test driver
remain neutral repository components.

Proxy enrollment uses the CLI compatibility check with a rendered application
snapshot. Inspect saved inputs with
`ioc-proxy-cli --config demos/mini-kube/example-mas/.local/ioc-proxy-cli/<context>/ioc.yaml compatibility`
after preparation. Blockers must be fixed before enrollment; unknowns still
require live qualification.

`mas.mode: register` explicitly creates one MAS, two agents and a separate MCP server,
verifies the stored IDs, and saves canonical inputs under
`.local/provisioning/<profile>`. Its durable CLI ownership receipt lives in
`.local/ioc-proxy-cli/<profile>/management-state/registration.json`. It associates the actual demo CE,
which allows the two intended edges and blocks credential-bearing delegation from
real Observe A2A evidence. An ambiguous creation requires
`DEMO_RECOVER_MAS_ID=<exact-owned-id>`; retries never select a MAS by name.

Adapter/service image tags default to `latest`; the CF database uses the published
`0.2.0` release required by the CF deployment (its registry has no `latest` tag).
Native image references are resolved to immutable digests
before admission. `DEMO_BUILD=true` builds this application; `DEMO_BUILD=false` reuses it.
`DEMO_IMAGES=local` selects the public local-development image policy. Envoy measures
its exact filter/Wasm/proxy ABI in a separate qualification phase, using the
pinned Go test container and cached public CF modules (`EXAMPLE_K8S_GO_MODULE_CACHE`
or `~/go/pkg/mod`). Qualification binaries never enter application images.
Kubernetes admission separately checks each actual Pod, generation and lease.

## Existing canonical identities

```sh
# Set mas.mode to existing in the YAML first.
ioc-proxy-cli up -f demos/mini-kube/example-mas/ioc.yaml
cp demos/mini-kube/example-mas/config/identities.yaml demos/mini-kube/example-mas/config/identities.test.yaml
# Onboard the actual MAS/two agents/MCP in CFN and fill all returned IDs.
DEMO_IDENTITY_FILE="$(pwd)/demos/mini-kube/example-mas/config/identities.test.yaml" ioc-proxy-cli app attach -f demos/mini-kube/example-mas/ioc.yaml
```

`mas.mode: existing` starts the platform without creating records. `attach` accepts
only the complete default-workspace identity artifact, verifies typed membership
for those exact supplied IDs during explicit CE association, and publishes the
protected identity ConfigMap. The runtime never resolves identities through CFN
names, URLs or telemetry. Secrets remain Kubernetes Secrets and never enter Helm
values, canonical IDs, console output or committed examples.

Both adapters retain the same MAS and exact workload references. Switch with:

```sh
ioc-proxy-cli up -f demos/mini-kube/example-mas/ioc.yaml
ioc-proxy-cli app verify -f demos/mini-kube/example-mas/ioc.yaml
# Set proxy.adapter to openshell in the YAML while Envoy is still active.
ioc-proxy-cli up -f demos/mini-kube/example-mas/ioc.yaml
ioc-proxy-cli app verify -f demos/mini-kube/example-mas/ioc.yaml
```

Keep Envoy active until the switch. The transition compares the complete
workload identities before retiring the previous adapter. If you already ran
`down`, first run `up` again with `proxy.adapter: envoy` on the same profile.

Both adapters require containerd inside Minikube so the CNI receives the protected
Pod UID; the Minikube driver remains Docker. New profiles use Kubernetes v1.35.1. An existing Docker-runtime
profile is rejected before startup rather than converted or deleted; select a
separate `EXAMPLE_K8S_PROFILE=ioc-example-mas-containerd` in the protected owner
environment and run `ioc-proxy-cli app cluster-up -f demos/mini-kube/example-mas/ioc.yaml`.
Use this profile from the start when exercising both adapters.

OpenShell additionally requires node `supplementalGroupsPolicy: Strict` support
and enforced Calico ingress/egress policies. Image staging uses immutable digests,
including cached CF/SCOPE images of another architecture.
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
| Coordinator | `ioc-example-mas-coordinator` |
| Worker | `ioc-example-mas-worker` |
| MCP | `ioc-example-mas-mcp` |
| Operator | `ioc-example-mas-enforcement-operator` |
| Event exporter | `ioc-example-mas-event-exporter` |

CF/SCOPE Deployments and Services use names such as `ioc-db`, `ioc-cfn-svc`,
`ioc-scope-api`, `ioc-clickhouse` and `ioc-otel-collector`. Initializer Jobs use
an `ioc-` prefix with their configuration revision. Existing PVC identities
are retained. Retire older database and registry Deployments before updating
the chart to these names.
Kubernetes adds ReplicaSet and Pod suffixes automatically. ServiceAccounts and
Pod selector labels keep their logical roles. Istio proxies are native sidecars;
their generated bindings remain operator-owned, as in NOA.
OpenShell uses separate native workload/supervisor Pods with upstream UUID names;
`app execution-containers` reports their actual Pod names and immutable UIDs.
Their canonical identity is still the same declared source Deployment reference.

Envoy uses dedicated ServiceAccounts, Istio CNI, application UID/GID10001,
qualified proxy admission and protected MCP loopback ingress.
The example declares connections and canonical IDs; it contains no manual
adapter route table. These declared paths do not imply
universal containment or mediation of arbitrary protocols.

```sh
ioc-proxy-cli app verify -f demos/mini-kube/example-mas/ioc.yaml
ioc-proxy-cli app port-forward -f demos/mini-kube/example-mas/ioc.yaml
# Coordinator: http://127.0.0.1:18110/ask
# Management API/UI: http://127.0.0.1:19000 and http://127.0.0.1:19001
```

`verify` requires current admitted grants, sends real ALLOW/BLOCK requests,
checks independent worker/MCP execution counts and stable actual Pod/application
instances, and independently reads committed exact MAS/trace/member CFN audits.
With Envoy, set `A2A_RESPONSE_ENABLED=true` in the owner environment before
running `up` and `verify`. The verifier also sends an allowed request whose
worker output matches the CE response rule. It checks that the worker and MCP
each executed once, the caller received HTTP 403 without the protected output,
and each proxy recorded the blocked response against its own allowed request.
A final allowed request checks that delivery recovers.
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
ioc-proxy-cli status -f demos/mini-kube/example-mas/ioc.yaml
ioc-proxy-cli app logs -f demos/mini-kube/example-mas/ioc.yaml
ioc-proxy-cli down -f demos/mini-kube/example-mas/ioc.yaml
```

`down` retires application bindings and stops the three workloads while retaining
CF/SCOPE services, Secrets, PVCs and data. It does not delete the profile, prune
volumes or alter other demos. All Python lifecycle scripts are grouped under
[scripts](scripts/), with explicit onboarding in [bootstrap](bootstrap/).

The small application HTTP endpoints carry an A2A message envelope; this example
does not implement a complete A2A AgentCard/server or replace the upstream A2A SDK.
Only the HTTP transport is supported; retired transport selections fail explicitly.

## Alignment with PR #380

Main includes the native operator from PR #380. This example owns its OpenShell
templates, strict runtime/CNI qualification, immutable artifact staging, current
identity/registry checks, Service routing, adapter transitions and CFN verification.
The [2026-11-13 live campaign](validation.md) passed both adapters with automatic
and external identities, plus watcher invalidation/recovery and real Observe/OXP
readback. Build the current operator locally when its image is not yet published;
use `DEMO_IMAGES=local` for that campaign. Docker keeps its independent setup and
validation record.

## Native image preparation

Image recipes and selectors follow the shared [image catalogue](../../../deployments/images.md).
Envoy prepares `node-guard` and `envoy-runtime` with its filter/Wasm/operator images;
OpenShell retains its middleware and native sandbox
images. The native guard is not installed in Docker Compose.

On a new dedicated profile, wait for Calico to become ready and check the
[versioned CNI chain](../noa/docs/configuration.md) before installing the guard.
[Check the IPv4 and IPv6 iptables backends](../README.md#envoy-node-guard-prerequisites).
If you create the operator namespace to provision its signing Secret before
the first `up`, label that **new** namespace for this demo on creation:

```sh
kubectl --context "$EXAMPLE_K8S_PROFILE" create namespace ioc-example-mas-operator
kubectl --context "$EXAMPLE_K8S_PROFILE" label namespace ioc-example-mas-operator ioc.cisco.com/demo=example-mas-minikube
```

Never relabel a namespace belonging to another installation. Follow the
[node guard guide](../../../deployments/node-guard/README.md#installation-inputs)
to provision the signing Secret in that namespace.

For Envoy, fill the node guard public key, existing signing Secret, exact CNI
conflist and DNS IPs in [the environment sample](config/.env.sample). No signing keys
are generated by image preparation. Source builds/pulls and loading use the selected
image policy; activation still requires the immutable installation artifacts and
qualification evidence. Offline rendering does not qualify a live deployment.

### CF/SCOPE deployment migration

The managed stack uses the SCOPE CF integration API, event exporter and normalization
worker. Follow the [image selectors and migration notes](../../../docs/dependencies.md#scope-cognition-fabric-integration)
when upgrading an existing installation. Docker demos require CF #139; retain
existing persistent data and CE callback rules.
