# NOA on Minikube

The native Helm chart deploys the published NOA application, execution receipts,
Observe SDK integration, demo CE, CFN, management UI and OXP platform. One shared
operator generates the selected adapter from protected canonical identities and
native Deployments, Services and connection settings.

```sh
make demo name=noa adapter=envoy infra=mini-kube action=doctor
make demo name=noa adapter=envoy infra=mini-kube action=up
make demo name=noa adapter=envoy infra=mini-kube action=verify
```

Use `adapter=shadi` for the native SHADi integration. `images=local|pull` selects
current-checkout or published enforcement images; `build=false` reuses application
helpers while pull mode still acquires the selected enforcement images. Install
Python dependencies in the environment selected by `PYTHON`:

```sh
python3 -m pip install -r demos/mini-kube/noa/requirements.txt
```

Set `AI_GATEWAY_BASE_URL`, `AI_GATEWAY_API_KEY` and `NOA_LLM_MODEL` in
`demos/mini-kube/noa/config/.env` or the shell. See
[configuration](docs/configuration.md) for image selectors, capacity, credentials
and environment precedence. Prerequisites include Docker, Helm, kubectl,
Minikube, crane and GHCR access. Local application builds also need Go 1.25.9.
Envoy automatically reuses an exact digest qualification record or measures its
ABI in a separate isolated test phase before enrollment. That phase uses the
pinned Go container and cached private modules (`NOA_K8S_GO_MODULE_CACHE` or
`$GOPATH/pkg/mod`, default `~/go/pkg/mod`), including in pull mode. Test binaries
stay in the qualification directory and never enter application images or the
controller. Native admission separately qualifies each actual workload. Published
amd64 application/worker images need emulation on ARM.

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
shared [identity artifact](config/identities.yaml). Both adapters use `noa` as
caller, `noa-moderator` as moderator, the same three specialists and the same MCP
server. Empty placeholder IDs are rejected.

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
the active kubectl context and reuses a healthy profile. Both adapters require a
platform with enforced NetworkPolicy; new profiles use Calico. Envoy uses the
pinned Istio CNI profile and dedicated per-workload ServiceAccounts. Every Envoy-adopted
application container has explicit UID and primary GID 10001, distinct from proxy
UID/GID 1337. The owning Deployment never embeds `istio-proxy`; the qualified
injector supplies the actual admitted proxy.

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

Envoy supports the qualified A2A and MCP tool-call profile. Opaque HTTPS model
traffic and UI ingress are unmediated; SHADi does not claim LLM mediation. Native
SHADi MCP remains experimental. Inspect discovered, mediated, unsupported and
blocked coverage on bindings. A rendered chart or ready Deployment is not proof
of live enforcement, CE interpretation or network isolation.

`action=config` renders public native manifests; it does not apply them.
`status`, `logs`, `execution-containers`, `cf-stop`, `cf-start`, `reset`, `down`,
`test`, `register-ce` and `attach` are also available. `down` stops NOA execution
and retains platform/data; `reset` explicitly clears audit records. Open local
UIs with `bash scripts/demos/run-noa-mini-kube.sh port-forward`: planner 18090,
explorer 18091, management API 9000, management UI 9001 and audit API 18082.

[Validation](docs/validation.md) separates current native CFN audit campaigns from
historical measurements. Rafael confirmed validation; the two Envoy CF-timeout
observations are classified as performance limits of the slow local machine.
Persistence readback passed independently. Current
`verify` checks exact canonical MAS/member IDs, SDK event references, independent
execution counters and bounded outage evidence within its declared coverage.

Audit defaults to `AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN`. The same resolved CFN
destination and timeout feed the operator's adapters and mediation-core; no extra
registry lookup or identity configuration is introduced. Local PostgreSQL/Explorer
remain debug facilities. Use rebuilt proxy images and the updated CFN (`latest` by
default), refreshing cached infrastructure images when reusing a profile.

Envoy, SHADi A2A and native SHADi MCP verifiers require active `INTERNAL_AND_CFN`
settings and independently read the selected records back from CFN after restoring
outage dependencies. Their evidence includes `cfn_audit` with exact record IDs;
missing, duplicate or changed records fail verification. This shares the CFN contract
checker with Compose. It does not establish production TLS or CE-release qualification.

## Names shared with Compose

Physical Deployment/Pod names follow the Compose `container_name` pattern.
`DEMO_CONTAINER_PREFIX` defaults to `ioc-scale-demo-noa` and accepts a lowercase
DNS label of 1–27 characters. Direct Helm renders use `deploymentPrefix`.

| Logical service | Deployment / Pod prefix |
|---|---|
| `operator` | `ioc-scale-demo-noa-enforcement-operator` |
| `mediation-core` | `ioc-scale-demo-noa-enforcement-mediation-core` |
| `frontend` | `ioc-scale-demo-noa-enforcement-explorer-ui` |
| `postgres` | `ioc-scale-demo-noa-enforcement-postgres` |
| `noa` | `ioc-scale-demo-noa-api` |
| `noa-moderator` | `ioc-scale-demo-noa-moderator` |
| `noa-schedule-agent` | `ioc-scale-demo-noa-schedule-agent` |
| `noa-itinerary-agent` | `ioc-scale-demo-noa-itinerary-agent` |
| `noa-concierge-agent` | `ioc-scale-demo-noa-concierge-agent` |
| `noa-mcp` | `ioc-scale-demo-noa-mcp` |
| `noa-ui` | `ioc-scale-demo-noa-ui` |
| `event-exporter` | `ioc-scale-demo-noa-event-exporter` |

OXP keeps the CF Compose names: `ioc-scale-oxp-api`, `ioc-scale-oxp-clickhouse`,
`ioc-scale-oxp-rabbitmq`, `ioc-scale-oxp-redis`, `ioc-scale-oxp-neo4j`,
`ioc-scale-oxp-otel-collector` and `ioc-scale-oxp-<worker>`. CFN/management names
already match Compose. Kubernetes registry and content-addressed initializer Jobs
retain their native infrastructure names.

Kubernetes adds ReplicaSet and Pod suffixes. Services, ServiceAccounts and application labels use logical role aliases
without the physical Pod prefix; PVC and credential names stay
stable. Istio proxies and SHADi hosts remain sidecars of their application Pods.
Generated per-MAS verifier names remain controller-owned and binding-scoped.

Provisioning receipts record the selected deployment prefix. Owner artifacts must
use the exact Deployment names above (or the configured prefix). Older short-name
receipts and workload refs are not supported. Changing the prefix recreates
Deployments: retire protected workloads and stop database/operator writers first,
retain PVCs and Secrets, and attach the same canonical MAS/member IDs with updated
workload refs. This does not change the database schema.
