<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA on Minikube

Use the [application YAML](ioc.yaml) with the [CLI and editable launcher](../../README.md#single-file-onboarding).
After preparing this demo's environment and prerequisites, run
`ioc-proxy-cli up -f demos/mini-kube/noa/ioc.yaml` from the repository root.
Use the same file with `plan`, `doctor`, `status` and `down`. Keep private
state and receipts under `.local/`. Use `ioc-proxy-cli app verify` with the same file for scenario verification.

The native Helm chart deploys the published NOA application, execution receipts,
Observe SDK integration, demo CE, CFN, management UI and SCOPE platform. One shared
operator generates the selected adapter from protected canonical identities and
native Deployments, Services and connection settings.

Docker and Minikube consume the same [NOA application wrappers](../../applications/noa).
The CLI checks the demo's rendered workload snapshot before proxy enrollment;
known blockers stop enrollment, while evidence, TLS and runtime qualification
remain explicit. Inspect the saved report with
`ioc-proxy-cli --config demos/mini-kube/noa/.local/ioc-proxy-cli/<context>/ioc.yaml compatibility`
after the native inputs have been prepared.

```sh
ioc-proxy-cli doctor -f demos/mini-kube/noa/ioc.yaml
ioc-proxy-cli up -f demos/mini-kube/noa/ioc.yaml
ioc-proxy-cli app verify -f demos/mini-kube/noa/ioc.yaml
```

Use `proxy.adapter: openshell` for the other native integrations. `DEMO_IMAGES=local|pull` selects
current-checkout or published enforcement images; `DEMO_BUILD=false` reuses application
helpers while pull mode still acquires the selected enforcement images. Install
Python dependencies in the environment selected by `PYTHON`:

```sh
python3 -m venv .venv
. .venv/bin/activate
export PYTHON="$PWD/.venv/bin/python"
"$PYTHON" -m pip install -r demos/mini-kube/noa/requirements.txt
"$PYTHON" -m pip install -e ./cli -e ./demos
# Go 1.26.11: prepare the cache before the offline Linux build/ABI qualification.
(cd backend && go mod download)
```

Run these commands from the repository root. Re-activate the environment in new
terminals; do not install demo dependencies into an externally managed system Python.
The launcher invokes the installed `ioc-proxy-cli` package with this interpreter;
there is no source-import fallback. The editable install above is the development
workflow. A built wheel can be installed instead for package qualification.

Registration, workspace binding, CE association, proxy enrollment, status and
retirement use the CLI. The CLI also applies the demo-owned shared CF/SCOPE/CE and
application Helm release; its names and persistent data remain unchanged. Native
input preparation, initialization waits, application activation and qualification
remain demo-owned. Enrollment returns before activation: the demo verifies prepared
templates (or admitted OpenShell
sandboxes), activates its application, and verifies current grants before recording
the owner selection. CLI receipts live in `.local/ioc-proxy-cli/<profile>/`.
OpenShell writes a private controller projection there while retaining the complete
canonical owner identity, including the routing caller.

`register-ce` requires an existing canonical identity. It prepares that identity's
CE policy and MAS file through scoped CLI updates, checks the existing Helm
ownership and resource versions, then starts and associates the CE. Application
replicas and templates remain under their existing lifecycle; no MAS is created
by this action. This also supports a platform first started with `mas.mode: existing`.

An existing proxy release without a CLI installation receipt is refused. Keep its
canonical `identities.json`, provisioning receipt, platform and PVCs. For an isolated
migration, select a fresh `NOA_K8S_PROFILE=ioc-noa-<name>` and attach the existing
identity using `mas.mode: existing DEMO_IDENTITY_FILE=/absolute/identities.json` against the same
registered platform; configuring that platform remains an owner task. Do not copy
or fabricate `installation.json` or remove the protected identity source. Updating
the original profile requires owner-verified receipt migration, which is not yet
automated. Incomplete legacy registration receipts require recovery of their exact
recorded MAS with the original bootstrap provisioner before attachment; the new
CLI must not create a replacement MAS. New CLI registrations resume from their
`management-state/registration.json`, including `DEMO_RECOVER_MAS_ID` when the
creation response was lost. Concurrent mutating runs for the same profile fail
with an actionable operation-lock error; inspection remains available.

If `NOA_K8S_GO_MODULE_CACHE` overrides the default cache, also
`export GOMODCACHE="$NOA_K8S_GO_MODULE_CACHE"` before `go mod download` and the
demo commands so local builds and ABI qualification use the same cache.
The container mounts this cache read-only with networking disabled. An empty cache
cannot be repaired during the build and can fail with a read-only-filesystem error.

Set `AI_GATEWAY_BASE_URL`, `AI_GATEWAY_API_KEY` and `NOA_LLM_MODEL` in
`demos/mini-kube/noa/config/.env` or the shell. See
[configuration](docs/configuration.md) for image selectors, capacity, credentials
and environment precedence. Prerequisites include Docker, Helm, kubectl,
Minikube, crane and GHCR access. Local application builds also need Go 1.26.11.
Envoy automatically reuses an exact digest qualification record or measures its
ABI in a separate isolated test phase before enrollment. That phase uses the
pinned Go container and cached public CF modules (`NOA_K8S_GO_MODULE_CACHE` or
`$GOPATH/pkg/mod`, default `~/go/pkg/mod`), including in pull mode. Test binaries
stay in the qualification directory and never enter application images or the
controller. Native admission separately qualifies each actual workload. Published
amd64 application/worker images need emulation on ARM.

## Prepare the native node guard (Envoy)

Before the first `up`, provision the administrator-owned inputs in the
[node guard installation guide](../../../deployments/node-guard/README.md#installation-inputs).
The example `.env` only contains commented placeholders; `doctor` does not validate
these inputs or prove physical containment. OpenShell does not use this guard.

1. Select the isolated profile and kubeconfig, then start the cluster without
   enrolling workloads:

   ```sh
   mkdir -p .local
   export NOA_K8S_PROFILE=ioc-noa-demo
   export KUBECONFIG="$PWD/.local/noa.kubeconfig"
   ioc-proxy-cli app cluster-up -f demos/mini-kube/noa/ioc.yaml
   kubectl --context "$NOA_K8S_PROFILE" create namespace ioc-noa-operator
   ```

   Reuse the namespace if it already exists. To switch later to OpenShell, start
   with its compatible containerd/Strict profile as described below; do not
   replace an existing incompatible cluster or its data.
2. Generate an Ed25519 signing key with your secret-management tooling. Create
   a Secret in `ioc-noa-operator` whose `seed` value is the **base64 text of the
   32 private seed bytes**, not a PEM key. For an existing protected seed file:

   ```sh
   kubectl --context "$NOA_K8S_PROFILE" -n ioc-noa-operator create secret generic noa-node-guard \
     --from-file=seed=/absolute/private/node-guard-seed-base64
   ```

   Keep the private seed out of Git and command output. Only its corresponding
   base64 32-byte **public** key belongs in the demo configuration.
3. Inspect the selected node's actual CNI conflist and cluster DNS addresses:

   ```sh
   minikube -p "$NOA_K8S_PROFILE" ssh -- ls /etc/cni/net.d
   kubectl --context "$NOA_K8S_PROFILE" -n kube-system get service kube-dns -o wide
   kubectl --context "$NOA_K8S_PROFILE" -n kube-system get endpointslices \
     -l kubernetes.io/service-name=kube-dns -o wide
   ```

   Set these values in `demos/mini-kube/noa/config/.env`:

   ```dotenv
   NOA_K8S_NODE_GUARD_PUBLIC_KEY=<base64 public key>
   NOA_K8S_NODE_GUARD_SIGNING_SECRET=noa-node-guard
   NOA_K8S_NODE_GUARD_CONFLIST=<actual conflist filename, e.g. 10-calico.conflist>
   NOA_K8S_NODE_GUARD_DNS_IPS=["<DNS Service IP>","<DNS endpoint IP>"]
   ```

   Include every approved DNS Service and endpoint IP: filtering occurs after
   DNAT. DNS endpoint changes can require configuration updates and workload
   rollout. Node-local DNS is unsupported by this profile.
4. [Check the node and guard iptables backends](../README.md#envoy-node-guard-prerequisites).
   Run `up`, then `verify`. Local image mode builds the guard and derivative
   Envoy runtime; pull mode needs matching immutable published artifacts. The
   qualification bundle binds those artifacts and the public signing authority.
   Missing inputs must fail startup; do not disable containment to bypass them.

## Identity and platform lifecycle

Default `mas.mode: register` explicitly provisions canonical agent records, a separate
MCP server and provider record, and binds the real CE policy to the returned IDs.
It writes `identities.json` and `mas-id` under `.local/provisioning/<profile>`;
the durable CLI registration receipt lives in
`.local/ioc-proxy-cli/<profile>/management-state/registration.json`. Native chart
inputs derive the CE policy from the canonical identity. The receipt enables
exact creation recovery; setup
never selects an existing MAS by name or URL. `DEMO_IDENTITY_DIRECTORY` selects
an absolute artifact directory. An ambiguous creation requires
`DEMO_RECOVER_MAS_ID=<exact-id>` against that profile's pending owned receipt.
The controller itself never reads CFN registrations.

The profile owns one registration receipt and one saved identity selection.
Completed legacy v2 provisioning receipts remain valid for their existing artifacts.
Switching adapters preserves the MAS, all six workload IDs and the logical CE
policy. To switch from Envoy, change `proxy.adapter` while Envoy is active and
run `up` on the same profile. The transition checks the active identities before
retirement. Running `down` first clears those active workloads. Completed bootstrap artifacts remain byte-identical. Envoy keeps the
caller’s HTTP `/ask` forwarding unmediated while retaining its native proxy and
physical admission; a policy rule alone does not add ingress coverage.

For an already onboarded MAS, supply every intended existing canonical ID in the
shared [identity artifact](config/identities.yaml). All adapters retain `noa` as
caller, `noa-moderator` as moderator, the same three specialists and the same MCP
server. Empty placeholder IDs are rejected. OpenShell keeps the complete six-role owner
artifact and CE policy, selecting only the moderator, three specialists and MCP server
as five native sandboxes. Its `noa` caller remains routing-only ingress.

```sh
# Set mas.mode to existing in the YAML first.
# Set proxy.adapter to envoy in the YAML.
ioc-proxy-cli up -f demos/mini-kube/noa/ioc.yaml
# Create/associate the real MAS, members, MCP server, provider and CE in CFN.
DEMO_IDENTITY_FILE=/absolute/path/identities.json ioc-proxy-cli app register-ce -f demos/mini-kube/noa/ioc.yaml
DEMO_IDENTITY_FILE=/absolute/path/identities.json ioc-proxy-cli app attach -f demos/mini-kube/noa/ioc.yaml
```

Attach derives the MAS from the complete artifact. A MAS ID alone cannot identify
its members. An explicit empty workload array requests retirement while retaining
application data and protected admission. It does not authorize a direct bypass.

Use an isolated profile with `NOA_K8S_PROFILE=ioc-noa-<session>` and its own
`KUBECONFIG`; the default profile is `ioc-istio-qualification`. Startup preserves
the active kubectl context and reuses a healthy profile. All adapters require a
platform with enforced NetworkPolicy; new profiles use Calico. Envoy uses the
pinned Istio CNI profile and dedicated per-workload ServiceAccounts. Every Envoy-adopted
application container has explicit UID and primary GID 10001, distinct from proxy
UID/GID 1337. The owning Deployment never embeds `istio-proxy`; the qualified
injector supplies the actual admitted proxy.

OpenShell starts a new profile with containerd and requires node support for
`supplementalGroupsPolicy: Strict`. Existing incompatible profiles are rejected;
select a separate `NOA_K8S_PROFILE` rather than replacing their data. The launcher
installs the pinned Agent Sandbox v0.1.1 controller and measures actual Calico
ingress/egress deny/allow behavior before enabling the native backend. Official
OpenShell v0.1.6 gateway, sandbox and supervisor images stay pinned by digest.
It supports `up`, `attach`, `images`, `config`, `doctor`, `verify`, `mcp-verify`,
`status`, `logs`, `execution-containers` and `down` through the public launcher.

```sh
export NOA_K8S_PROFILE=ioc-noa-openshell
export KUBECONFIG=/absolute/path/noa-openshell.kubeconfig
# Set proxy.adapter to openshell in the YAML.
ioc-proxy-cli doctor -f demos/mini-kube/noa/ioc.yaml
ioc-proxy-cli up -f demos/mini-kube/noa/ioc.yaml
ioc-proxy-cli app mcp-verify -f demos/mini-kube/noa/ioc.yaml
```

Full OpenShell qualification additionally requires an independently observed model
receiver via `NOA_OPENSHELL_LLM_RECEIPT_URL` and explicit
`NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true`. It exercises A2A/MCP/LLM ALLOW/BLOCK,
concurrent sessions, direct TCP/alternate-route denial, middleware/CFN outages and
fresh recovery. The receipt must count the actual configured upstream; an audit
decision alone cannot establish execution or non-execution. `mcp-verify` runs only
native MCP cases and CFN readback without model or outage qualification.

The Envoy path keeps application destination addresses and installs transparent
native Go/Wasm interception. MCP keeps Service port 8001, targets protected ingress
8002 and binds the backend to loopback 8001. Its single immutable one-shot guard
has the exact qualified security context and no commands, environment, mounts or
hooks. The operator validates each actual admitted Pod, owner, ServiceAccount,
endpoints, configuration, credentials and grant; replacement Pods inherit no
approval.

This demo owns its shared application wrappers, UI, onboarding client, verification,
environment and Helm assets. It builds reusable backend/operator components from
the repository and consumes published NOA, Observe SDK and CE dependencies.
It does not load files from the Docker demo.

Envoy supports qualified A2A, MCP tool-call and explicitly configured provider
routes. Opaque HTTPS and UI ingress have separate coverage boundaries. Functional
ALLOW/BLOCK requires independent execution evidence and exact CE/SCOPE references.

Tests must execute against the actual application images and dependency versions.

Inspect discovered, mediated, unsupported and blocked coverage on bindings. A rendered chart or ready Deployment is not proof
of live enforcement, CE interpretation or network isolation.

`app config` renders public native manifests; it does not apply them.
`status`, `logs`, `execution-containers`, `cf-stop`, `cf-start`, `reset`, `down`,
`test`, `register-ce` and `attach` are also available. `down` stops NOA execution
and retains platform/data; `reset` explains CFN audit ownership without deleting data.

After a Minikube stop/start, OpenShell sandboxes can remain at zero replicas
while the client waits for their tunnels. If the selected profile shows
`PinnedOpenShellKubernetesDriverUnavailable` and all five NOA sandboxes
have zero desired replicas, retire and reactivate them with the same owner
configuration. This retains the MAS identity, CF platform and audit data.

```sh
ioc-proxy-cli down -f demos/mini-kube/noa/ioc.yaml
# Set proxy.adapter to openshell in the YAML.
DEMO_IMAGES=pull DEMO_BUILD=false ioc-proxy-cli up -f demos/mini-kube/noa/ioc.yaml
```

`up` neither verifies the demo nor opens local UI ports. In another terminal with
the same profile, kubeconfig and Python environment, run:

```sh
ioc-proxy-cli app port-forward -f demos/mini-kube/noa/ioc.yaml
```

Select the currently running adapter. This serves planner 18090, management API
9000 and management UI 9001 until Ctrl-C; it does not stop workloads.

[Validation](docs/validation.md) separates current native CFN audit campaigns from
historical measurements. Rafael confirmed validation; the two Envoy CF-timeout
observations are classified as performance limits of the slow local machine.
Persistence readback passed independently. Current
`verify` checks exact canonical MAS/member IDs, SDK event references, independent
execution counters and bounded outage evidence within its declared coverage.
The Envoy missing-context check stops both the SCOPE API and the event exporter.
The direct CE callback can still supply exact pre-call evidence when SCOPE alone
is unavailable. The verifier restores both deployments before testing recovery.

Audit goes directly to CFN through `CF_ENFORCEMENT_*`, using the same endpoint and
authentication as enforcement. `AUDIT_QUEUE_CAPACITY` (256) and `AUDIT_RPC_TIMEOUT`
(2s) bound best-effort delivery. CF/SCOPE databases remain external; the demo installs
no proxy PostgreSQL or journal service. Existing data and volumes are retained.

Envoy and OpenShell verifiers independently read selected records
from CFN after restoring outage dependencies. Evidence includes `cfn_audit` with
exact IDs; missing, duplicate or changed records fail verification. Historical
validation remains dated evidence for its prior architecture.

The protected native profile requires containerd and a Calico CNI chain at
version `1.0.0`. Existing Docker-runtime profiles are preserved and refused;
select a separate `NOA_K8S_PROFILE`. Prepare the versioned Calico chain before
node-guard installation as described in [configuration](docs/configuration.md).

## Names shared with Compose

The chart gives NOA Deployments and Services explicit `ioc-` names.
`DEMO_CONTAINER_PREFIX` defaults to `ioc-noa` for the NOA Deployments and accepts
a lowercase DNS label of 1–27 characters. Direct Helm renders use
`deploymentPrefix`. The Service DNS names stay stable when that prefix changes.

| Logical service | Deployment / Pod prefix |
|---|---|
| `operator` | `ioc-noa-enforcement-operator` |
| `noa` | `ioc-noa-api` |
| `noa-moderator` | `ioc-noa-moderator` |
| `noa-schedule-agent` | `ioc-noa-schedule-agent` |
| `noa-itinerary-agent` | `ioc-noa-itinerary-agent` |
| `noa-concierge-agent` | `ioc-noa-concierge-agent` |
| `noa-mcp` | `ioc-noa-mcp` |
| `noa-ui` | `ioc-noa-ui` |
| `event-exporter` | `ioc-noa-event-exporter` |

The platform uses names such as `ioc-db`, `ioc-cfn-svc`, `ioc-scope-api`,
`ioc-clickhouse` and `ioc-otel-collector`. Initializer Jobs receive an `ioc-`
prefix and a revision based on their inputs.

Kubernetes adds ReplicaSet and Pod suffixes. Service selectors and ServiceAccounts
keep their logical roles. PVCs and credential names retain their existing identities.
Istio proxies remain sidecars of their application Pods.
OpenShell's physical sandbox/supervisor Pods use upstream UUID names; the table
describes its stopped source Deployments and routing/UI workloads.

Provisioning receipts record the selected deployment prefix. Owner artifacts must
use the exact Deployment names above or the configured prefix. To upgrade an
installation with older names, retire the protected workloads and remove the old
Deployments before applying the chart. Keep the PVCs and Secrets and attach the
same canonical MAS/member IDs with updated workload references. The setup rejects
an upgrade while old Deployments can still mount a shared database or registry PVC.

### New contained native profiles

For new Envoy enrollment, select `NODE_GUARD_IMAGE` and configure
`NOA_K8S_NODE_GUARD_PUBLIC_KEY`, `NOA_K8S_NODE_GUARD_SIGNING_SECRET`,
`NOA_K8S_NODE_GUARD_CONFLIST` and JSON `NOA_K8S_NODE_GUARD_DNS_IPS`.
Envoy also requires the measured derivative `ENVOY_RUNTIME_IMAGE`. NOA-specific
`NOA_K8S_NODE_GUARD_IMAGE` / `NOA_K8S_ENVOY_RUNTIME_IMAGE` overrides remain supported.
The public key must match the existing operator-namespace signing Secret (`seed` key).
See the [node guard guide](../../../deployments/node-guard/README.md). Older ABI-only bundles
cannot authorize this startup contract. The launcher does not infer these platform facts.

## Native image preparation

Image recipes and selectors follow the shared [image catalogue](../../../deployments/images.md).
Envoy prepares `node-guard` and `envoy-runtime` with its filter/Wasm/operator images;
OpenShell retains its middleware and native sandbox
images. The native guard is not installed in Docker Compose.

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
