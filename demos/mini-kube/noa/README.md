<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA on Minikube

The native Helm chart deploys the published NOA application, execution receipts,
Observe SDK integration, demo CE, CFN, management UI and SCOPE platform. One shared
operator generates the selected adapter from protected canonical identities and
native Deployments, Services and connection settings.

```sh
make demo name=noa adapter=envoy infra=mini-kube action=doctor
make demo name=noa adapter=envoy infra=mini-kube action=up
make demo name=noa adapter=envoy infra=mini-kube action=verify
```

Use `adapter=shadi` or `adapter=openshell` for the other native integrations. `images=local|pull` selects
current-checkout or published enforcement images; `build=false` reuses application
helpers while pull mode still acquires the selected enforcement images. Install
Python dependencies in the environment selected by `PYTHON`:

```sh
python3 -m venv .venv
. .venv/bin/activate
export PYTHON="$PWD/.venv/bin/python"
"$PYTHON" -m pip install -r demos/mini-kube/noa/requirements.txt
# Go 1.26.11: prepare the cache before the offline Linux build/ABI qualification.
(cd backend && go mod download)
```

Run these commands from the repository root. Re-activate the environment in new
terminals; do not install demo dependencies into an externally managed system Python.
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

## Prepare the native node guard (Envoy/SHADi)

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
   DEMO_ADAPTER=envoy bash scripts/demos/run-noa-mini-kube.sh cluster-up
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
4. Run `up`, then `verify`. Local image mode builds the guard and derivative
   Envoy runtime; pull mode needs matching immutable published artifacts. The
   qualification bundle binds those artifacts and the public signing authority.
   Missing inputs must fail startup; do not disable containment to bypass them.

## Identity and platform lifecycle

Default `bootstrap=yes` explicitly provisions canonical agent records, a separate
MCP server and provider record, and binds the real CE policy to the returned IDs.
It writes `identities.json`, `ce-config.json`, `mas-id` and a durable provisioning
receipt under `.local/provisioning/<profile>`. These are generated
public deployment inputs. The receipt enables exact creation recovery; setup
never selects an existing MAS by name or URL. `DEMO_IDENTITY_DIRECTORY` selects
an absolute artifact directory. An ambiguous creation requires
`recover_mas_id=<exact-id>` against that directory's pending owned receipt.
The controller itself never reads CFN registrations.

The profile owns one v2 provisioning receipt and one saved identity selection.
Switching adapters preserves the MAS, all six workload IDs and the logical CE
policy. Completed bootstrap artifacts remain byte-identical. Envoy keeps the
caller’s HTTP `/ask` forwarding unmediated while retaining its native proxy and
physical admission; a policy rule alone does not add ingress coverage.

For an already onboarded MAS, supply every intended existing canonical ID in the
shared [identity artifact](config/identities.yaml). All adapters retain `noa` as
caller, `noa-moderator` as moderator, the same three specialists and the same MCP
server. Empty placeholder IDs are rejected. OpenShell keeps the complete six-role owner
artifact and CE policy, selecting only the moderator, three specialists and MCP server
as five native sandboxes. Its `noa` caller remains routing-only ingress.

```sh
make demo name=noa adapter=envoy infra=mini-kube bootstrap=no action=up
# Create/associate the real MAS, members, MCP server, provider and CE in CFN.
make demo name=noa adapter=envoy infra=mini-kube action=register-ce
make demo name=noa adapter=envoy infra=mini-kube bootstrap=no action=attach identity=/absolute/path/identities.json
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
make demo name=noa adapter=openshell infra=mini-kube action=doctor
make demo name=noa adapter=openshell infra=mini-kube action=up
make demo name=noa adapter=openshell infra=mini-kube action=mcp-verify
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

SHADi applications expose native connection/integration facts. The controller
creates private IPC sidecars, loopback HTTP executors, per-MAS verifier,
credentials, peer membership and NetworkPolicy. MCP retains its separate supplied
MCP-server identity. Host and verifier images must be immutable qualified digests.
This demo owns its application wrappers, UI, onboarding client, verification,
environment and Helm assets. It builds reusable backend/operator components from
the repository and consumes published NOA, Observe SDK and CE dependencies.
It does not load files from the Docker demo.

Envoy supports qualified A2A, MCP tool-call and explicitly configured provider
routes. Native SHADi adapts NOA model clients to the trusted provider Unix socket.
Opaque HTTPS and UI ingress have separate coverage boundaries. Native SHADi MCP
remains experimental. The local HTTP model qualification establishes functional
ALLOW/BLOCK and CE event correlation. The trusted provider publishes the retained
model body to the local collector, creates a fresh authorization span and submits
that reference to CF. Each repeated request gets a new event and decision. The
SHADi verifier can additionally run substitution/replay probes from the application
UID when `NOA_SHADI_PROVIDER_RECEIPT_URL` explicitly names an independent model
receiver endpoint returning JSON with an integer `count`. These probes use the
model configured in the deployed application and check independent effects,
persisted audit and exact CE/SCOPE input. Standard verification requires no model
fixture or receiver counter.

The Python exporter shim, private Observe APIs and LangChain callback integration
are demo-specific. The 2026-11-24 isolated campaign tested Observe SDK 1.1.2 over
the existing NOA images and dependencies. The published NOA base and Example MAS
requirements currently use 1.1.1. A newer tag alone does not establish compatibility.
Tests must execute against the actual application images and dependency versions.

Inspect discovered, mediated, unsupported and blocked coverage on bindings. A rendered chart or ready Deployment is not proof
of live enforcement, CE interpretation or network isolation.

`action=config` renders public native manifests; it does not apply them.
`status`, `logs`, `execution-containers`, `cf-stop`, `cf-start`, `reset`, `down`,
`test`, `register-ce` and `attach` are also available. `down` stops NOA execution
and retains platform/data; `reset` explains CFN audit ownership without deleting data.
`up` neither verifies the demo nor opens local UI ports. In another terminal with
the same profile, kubeconfig and Python environment, run:

```sh
make demo name=noa adapter=envoy infra=mini-kube action=port-forward
```

Select the currently running adapter. This serves planner 18090, management API
9000 and management UI 9001 until Ctrl-C; it does not stop workloads. The equivalent
launcher command is `bash scripts/demos/run-noa-mini-kube.sh port-forward`.
Its `run` action combines startup, verification and these port-forwards.

[Validation](docs/validation.md) separates current native CFN audit campaigns from
historical measurements. Rafael confirmed validation; the two Envoy CF-timeout
observations are classified as performance limits of the slow local machine.
Persistence readback passed independently. Current
`verify` checks exact canonical MAS/member IDs, SDK event references, independent
execution counters and bounded outage evidence within its declared coverage.

Audit goes directly to CFN through `CF_ENFORCEMENT_*`, using the same endpoint and
authentication as enforcement. `AUDIT_QUEUE_CAPACITY` (256) and `AUDIT_RPC_TIMEOUT`
(2s) bound best-effort delivery. CF/SCOPE databases remain external; the demo installs
no proxy PostgreSQL or journal service. Existing data and volumes are retained.

Envoy, SHADi A2A/MCP and OpenShell verifiers independently read selected records
from CFN after restoring outage dependencies. Evidence includes `cfn_audit` with
exact IDs; missing, duplicate or changed records fail verification. Historical
validation remains dated evidence for its prior architecture.

The protected native profile requires containerd and a Calico CNI chain at
version `1.0.0`. Existing Docker-runtime profiles are preserved and refused;
select a separate `NOA_K8S_PROFILE`. Prepare the versioned Calico chain before
node-guard installation as described in [configuration](docs/configuration.md).

## Names shared with Compose

Physical Deployment/Pod names follow the Compose `container_name` pattern.
`DEMO_CONTAINER_PREFIX` defaults to `ioc-scale-demo-noa` and accepts a lowercase
DNS label of 1–27 characters. Direct Helm renders use `deploymentPrefix`.

| Logical service | Deployment / Pod prefix |
|---|---|
| `operator` | `ioc-scale-demo-noa-enforcement-operator` |
| `noa` | `ioc-scale-demo-noa-api` |
| `noa-moderator` | `ioc-scale-demo-noa-moderator` |
| `noa-schedule-agent` | `ioc-scale-demo-noa-schedule-agent` |
| `noa-itinerary-agent` | `ioc-scale-demo-noa-itinerary-agent` |
| `noa-concierge-agent` | `ioc-scale-demo-noa-concierge-agent` |
| `noa-mcp` | `ioc-scale-demo-noa-mcp` |
| `noa-ui` | `ioc-scale-demo-noa-ui` |
| `event-exporter` | `ioc-scale-demo-noa-event-exporter` |

The SCOPE API Deployment is `ioc-scale-scope-api`. Existing stateful infrastructure
keeps `ioc-scale-oxp-clickhouse`, `ioc-scale-oxp-rabbitmq`, `ioc-scale-oxp-redis`
and `ioc-scale-oxp-neo4j`; the collector and normalization keep
`ioc-scale-oxp-otel-collector` and `ioc-scale-oxp-norm`. CFN/management names are
unchanged. Initializer Jobs now use the `scope-` prefix. These deliberate legacy
names preserve existing resources; they no longer mirror every upstream Compose
container name.

Kubernetes adds ReplicaSet and Pod suffixes. Services, ServiceAccounts and application labels use logical role aliases
without the physical Pod prefix; PVC and credential names stay
stable. Istio proxies and SHADi hosts remain sidecars of their application Pods.
Generated per-MAS verifier names remain controller-owned and binding-scoped.
OpenShell's physical sandbox/supervisor Pods use upstream UUID names; the table
describes its stopped source Deployments and routing/UI workloads.

Provisioning receipts record the selected deployment prefix. Owner artifacts must
use the exact Deployment names above (or the configured prefix). Older short-name
receipts and workload refs are not supported. Changing the prefix recreates
Deployments: retire protected workloads and stop database/operator writers first,
retain PVCs and Secrets, and attach the same canonical MAS/member IDs with updated
workload refs. This does not change the database schema.

### New contained native profiles

For new Envoy/SHADi enrollment, select `NODE_GUARD_IMAGE` and configure
`NOA_K8S_NODE_GUARD_PUBLIC_KEY`, `NOA_K8S_NODE_GUARD_SIGNING_SECRET`,
`NOA_K8S_NODE_GUARD_CONFLIST` and JSON `NOA_K8S_NODE_GUARD_DNS_IPS`.
Envoy also requires the measured derivative `ENVOY_RUNTIME_IMAGE`. NOA-specific
`NOA_K8S_NODE_GUARD_IMAGE` / `NOA_K8S_ENVOY_RUNTIME_IMAGE` overrides remain supported.
The public key must match the existing operator-namespace signing Secret (`seed` key).
See the [node guard guide](../../../deployments/node-guard/README.md). Older ABI-only bundles
cannot authorize this startup contract. The launcher does not infer these platform facts.

The SHADi application uses UID 10001 and the trusted host uses UID 65532.
The UI sends questions to the trusted ingress for the NOA caller. The moderator
and specialists use the operator-generated Unix socket for configured model calls.
Observe SDK exporters send OTLP on a separate socket connected to the trusted collector relay.
Full live qualification of this native profile is tracked separately from historical demo evidence.

## Native image preparation

Image recipes and selectors follow the shared [image catalogue](../../../deployments/images.md).
Envoy prepares `node-guard` and `envoy-runtime` with its filter/Wasm/operator images;
SHADi prepares `node-guard` with the existing verifier and host images. Provider
mediation uses the verifier image. OpenShell retains its middleware and native sandbox
images. The native guard is not installed in Docker Compose.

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
