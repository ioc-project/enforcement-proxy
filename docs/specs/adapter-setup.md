# Automatic adapter setup and deployment identities

<!-- kind: source -->

Status: accepted contract, aligned with main on 2026-11-18 under
[ADR 0044](../decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md),
amended by [ADR 0048](../decisions/0048-envoy-protected-workloads-deny-network-bypass.md)
and [ADR 0049](../decisions/0049-native-node-guard-and-proxy-startup-fencing.md)
for protected-route and native process-start containment. Earlier live campaigns do not
qualify the new protected profile; its dated controls have separate evidence.
The shared `ioc-operator` now has Docker/Compose and Kubernetes reconciliation paths for
Envoy/sidecar and experimental native OpenShell. Code, offline validation and live qualification are separate evidence;
Beads `lqyw` tracks the runtime acceptance matrix.

**Docker OpenShell on main - 2026-11-09:** Docker `RUNTIME_ADAPTER=openshell` uses
the same identity input, protected native Compose context and generation/lease ownership. The
controller provisions actual v0.1.6 sandboxes through the pinned CLI and binds authenticated
gateway UUIDs, rather than leaving selected original containers running. Gateway installation
trust is a prerequisite for generic adoption; the [NOA demo](../../qualification/docker-compose/noa/openshell/README.md)
generates its own scoped gateway, TLS/JWT trust and registration from existing demo inputs.
No owner-maintained adapter routes or additional CFN registry queries are added. Its
[middleware contract](openshell-middleware.md) is separately pinned and records scoped local real
CF/OXP evidence. The experimental Kubernetes path now implements native v0.1.6 discovery,
provisioning, physical qualification, activation and retirement through the Kubernetes compute
driver. The [dated native qualification](../../deployments/helm/ioc-enforcement-proxy/operator.md#native-qualification-2026-11-10)
covers the upstream gateway/driver, sandbox exec, physical resource contract and CNI enforcement.
The [NOA Minikube campaign](../../qualification/mini-kube/noa/docs/validation.md) and independent
[example-mas Docker](../../qualification/docker-compose/example-mas/validation.md) and
[Minikube](../../qualification/mini-kube/example-mas/validation.md) campaigns record native CFN
flows, external identity attachment and scoped lifecycle evidence. Their named local
results do not establish production qualification or accept the Proposed LLM release amendment.

Docker owners provide one identity YAML and the installation environment. The reusable launcher
captures the native Compose project, working directory, files and env-file inputs and enrolls
that deployment into the shared controller. The controller recompiles its protected environment
on authoritative resync. The strict versioned descriptor is generated internal state, never an
owner-authored setup file. Kubernetes consumes protected, labelled identity ConfigMaps in its
explicit namespace scope. Both generate adapter configuration and workload identity settings;
neither reads the CFN registry. There is no manual adapter-config compatibility path.
The [existing Compose deployment](../../deployments/compose/enforcement-proxy-runtime/README.md)
contains the controller, installation environment sample and
[identity template](../../deployments/compose/enforcement-proxy-runtime/identities.yaml.sample).
The [Helm chart](../../deployments/helm/ioc-enforcement-proxy/README.md) installs the Kubernetes controller.

The [generic setup CLI](../../cli/README.md) wraps these installation paths with bundled resources
and published images. It accepts existing canonical identities or explicitly registers a MAS
through the management API, and can provision CF/SCOPE and manage an optional CE. Those management
operations are separate from the controller's discovery and reconciliation contract below.
Image-based enrollment requires no source checkout. Owners still supply native application
Compose files or existing Kubernetes workloads and adapter prerequisites; the CLI ships no
built-in demo profiles and does not own application runtimes or scenario verification.

The [standalone examples](../../demos/README.md) use the native version 2
configuration. The installed CLI resolves `ioc.yaml` in an application directory
without `setup.yaml`. Explicit file selection takes precedence. The supplied Compose profiles
[manage a local platform](#native-compose-platform-ownership-with-schema-v2).
With external CF, owners can supply existing identities or register against
a bound workspace. Registration can associate an existing CE after checking
membership, the selected CFN and readiness. The controller receives canonical
identities in either mode.

Compose owners may explicitly request `runtime.build` before registration.
Envoy's optional `runtime.ingress` maps agent services to dedicated trusted
ingress peers. Startup rejects existing peers without a matching local receipt.
Shutdown retires enforcement and stops the recorded container IDs after checking
the engine, installation, project, service and working directory. Other application
services and volumes are outside this cleanup. Kubernetes owners supply existing
Deployments and cluster prerequisites. Native Envoy uses qualified administrator
values. The OpenShell profile requires explicit sandbox and CNI evidence.

Third-party applications can separately select an installed `ioc_proxy_cli.launchers`
entry point with `runtime.lifecycle: application`. YAML cannot supply executable
commands. The [integration fixtures](../../qualification/README.md) keep their
own staged documents, activation barriers, receipt directories and locks.
Their private `runtime.lifecycle: staged` documents reject direct activation.
Native Kubernetes owners stage enrollment
before application activation and use conditional identity-source retirement before
draining workloads. CE-only updates must preserve application replicas and bind
canonical policy, MAS state and callback configuration to the selected identities.
CLI tests and rendered plans do not replace live qualification of each matrix cell.
The CLI's [local qualification records](../../cli/README.md#track-live-qualification-separately)
keep static compatibility separate from owner-reported campaign evidence. A pre-campaign
snapshot binds local installation inputs, declared scope/versions and CLI resources;
record/status operations detect changed or unavailable local evidence without querying
live services. Matching evidence is neither a controller grant nor runtime attestation,
and does not clear compatibility blockers or qualify other adapters/flows.

### Cognition Fabric and SCOPE image adoption

CF source and contract links use `ioc-project/cognition-fabric`; Go dependencies adopt
[module identities from CF #135](enforcement-contract.md#repository-transfer-and-go-module-adoption).
The managed Docker and Kubernetes stacks follow the CF #139 deployment topology:
`ioc-analytics-api`, SCOPE initializers, normalization only, and event export.
The bundled platform and the qualification stacks use SCOPE CF integration
images. The CLI defaults to empty exporter rules. The qualification fixtures
configure callbacks to their Demo CE. The API enables CF endpoints and disables
reload.

The [dependency guide](../dependencies.md#scope-cognition-fabric-integration) owns
image selectors, compatibility aliases, migration instructions and upstream versions.
Existing persistence identities and RabbitMQ exchange `claris` are preserved.
The standalone Compose examples use the deployment assets bundled in the CLI.
Docker qualification launchers that overlay a sibling CF checkout require
CF #139, merged into upstream `main` on 2026-11-26. The proxy adoption and image/chart publication are recorded in the
[image migration guide](../../deployments/images.md#published-repository-migration).
Configuration and build checks
do not establish live CF/CE qualification.

### Controller lifecycle

Docker watches projected lifecycle events and performs periodic complete observations. A durable
multi-installation supervisor handles configuration replacement, removal and restart. Selected
Linux application images require the supported POSIX integration: `/bin/sh`, `/bin/sleep`,
`/bin/readlink`, private Linux PID namespaces and PID-1 metadata and a configured, effective application readiness probe. The controller selects
that integration and generates the known adapter probes; owners do not configure adapter healthchecks. The controller resolves actual image IDs/commands, creates physical replica slots,
unique credentials and immutable startup scripts, then qualifies the actual container before
releasing its process. Startup receipts bind the exact Docker container, PID namespace and
PID-1 start time and a fresh kernel-generated process nonce kept in a private container tmpfs.
Sharing a network namespace does not share that process identity; a reboot cannot revive an
old receipt by reusing kernel namespace numbers. Host/shared
PID namespaces are unsupported. Recreated instances cannot reuse a prior startup receipt. Original Compose
services remain the authoritative logical references; replicas share the supplied member ID.

Physical Docker slots inherit each captured native Compose file in its original order through
reference-only generated fragments, followed by the controller's final overrides. Compose retains
owner environment and env-file values, platform, readiness and security settings; generated
fragments contain source paths and service references, never copies of those owner values.
A single physical Docker slot preserves its native `container_name` declaration;
multiple replicas retain unique generated names. Logical service references and
canonical workload identities do not change with the container display name.
The applied generation's provenance includes these fragments. Native service-level `extends`
remains resolved by Compose. Top-level `include` is currently unsupported for physical replica
inheritance and fails explicitly, including when a captured file partially overrides an included
service; selected services must be defined in the captured native files. A separate native
`config --no-env-resolution` observation supplies only env-file and label-file references and normalized mount
metadata, preserving project-directory path resolution when native files live in other directories.
No env-file values are copied into generated artifacts.

OpenShell currently requires one replica per MCP service because its TCP ingress tunnels have
no MCP session affinity; other adapters retain their existing replica behavior.

Kubernetes discovers exact workload owners, Services, EndpointSlices and Pods. It propagates the
identity envelope, generates profiles and qualified per-Pod bindings, and stages
native Istio integration or OpenShell sandboxes according to the selected adapter. Runtime gates recheck the
current generation before CF and immediately before releasing an ALLOW. Leases expire within
30 seconds of lost authoritative observation. Audit delivery health is reported separately and
never gates enforcement. Live Docker and Minikube acceptance must be recorded for the rebuilt
images; passing unit tests or rendering manifests does not establish that evidence.

For a guarded native MCP backend, the generated Istio configuration replaces the exact
inbound cluster with a `STATIC` loopback endpoint and `ROUND_ROBIN` policy. It does not
merge an endpoint into an incompatible `ORIGINAL_DST` cluster. Qualification checks
the active cluster type, load-balancing policy and protected backend address.

Protected native Envoy workloads deny unmatched inbound requests. Administrators may
explicitly declare public application ingress in the Pod-template annotation
`ioc.cisco.com/public-ingress`, for example
`[{"method":"POST","path":"/ask","port":8000}]`. Each entry selects an exact
method/path and one declared application TCP port; arbitrary clusters, proxy/admin
ports, wildcards and business-route shadowing are rejected. These routing-only
capabilities do not call CF and grant no outbound access. Installation-owned ingress
authentication and NetworkPolicy still apply. The NOA demo declares only its caller's
`POST /ask` entry; its UI ingress policy remains restricted to `noa-ui`.

## Canonical input and native projections

Updated 2026-11-09. The Docker OpenShell profile uses the canonical identity and reconciliation
model described in [ADR 0044](../decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md).
The Docker NOA demo accepts one complete canonical identity YAML for both adapters.
An internal `identity_projection` maps exact canonical `workload_ref` values to native Compose
references; an empty target explicitly omits a routing-only caller. It must cover every declared
workload, remain in the same project and produce unique target references. It never changes IDs
or matches CFN names/URLs. Generic OpenShell applications whose native references already match
the canonical input require no projection. An explicit empty workload array retains the common
retirement semantics.

The packaged controller reads the canonical input itself on every reconciliation and before
activation. Its entire normalized revision participates in the desired fingerprint, including
omitted caller identities. Generated native receipts record `workload_ref`, service and actual
sandbox UUID separately from canonical MAS/member IDs. Middleware mappings also retain that
reference as provenance; JWT authentication still selects the sandbox UUID. Verification resolves
roles by reference plus expected ID, preserving equal ID strings across distinct resource kinds.
New native UUIDs or process instances
invalidate the old lease and require fresh generation qualification. Authentication, ownership,
scoped retirement, trust checks and bounded fail-closed gates remain required in both modes.

An optional internal `identity_receipt` protects bootstrap-owned Docker artifacts: version 2,
complete, exact project/MAS and matching `identities.json`/`mas-id` hashes are required before
planning and activation. This is provisioning ownership, not CFN membership verification.
External owner input has no provisioning receipt; native resource ownership receipts remain
mandatory. External CE output must not overwrite an owned bootstrap directory.

### Contract for the demos-reorganization migration

The separate `ioc-proxy-cli-demos` migration must carry these source contracts together; no files
in that repository were modified by this implementation.

| Input/output | Required behavior |
|---|---|
| `RUNTIME_IDENTITY_FILE`, `DEMO_CANONICAL_IDENTITY_FILE` | Same absolute canonical owner YAML/JSON for every adapter; no frozen OpenShell identity file. |
| `RUNTIME_IDENTITY_PROJECTION` | Generated JSON map, canonical scoped ref to native scoped ref; `{}` for Envoy. NOA maps moderator to `noa`, omits caller `noa`, and preserves specialist/MCP refs. No IDs or routes in this map. |
| `RUNTIME_IDENTITY_RECEIPT` | Absolute owned receipt path for bootstrap output; empty for external attachment. Internal descriptor fields are `identity_projection` and `identity_receipt`. |
| CE outputs | `.local/automatic` for owned provisioning; `.local/external` for attachment. Keep `DEMO_CE_INPUT_DIGEST` recreation on changed policy/MAS bytes. |
| `register-ce` / `attach` | Accept `adapter=openshell identity=/absolute/identities.yaml`; validate all roles/provider before mutations. `register-ce` can precede attachment. |
| OpenShell helper | `validate` checks canonical/owned input; the former `project` action and generated `openshell/identities.yaml` are removed. |
| Qualification | Test bootstrap yes/no, invalid input before mutation, both adapters with unchanged IDs, atomic YAML update, native recreation and old-generation denial against real CF/CE/SCOPE. Offline tests are separate evidence. |


## Ownership and boundary

The deployment owner supplies existing canonical MAS, agent and MCP server IDs once. A shared
controller propagates them to workloads and generates the selected Envoy + sidecar or
OpenShell setup.
Endpoints, routes and runtime integration come from platform discovery, existing application
connection settings and reusable installation policy. The controller watches these inputs for updates.

The native controller performs no CFN registry reads, membership checks, management writes or name/URL joins. No
`GetMASIdentity` method, discovery token or new CFN contract is required. The existing
[GetDisposition contract](enforcement-contract.md) still governs per-call enforcement. Audit
destinations and CFN ingestion remain governed by [audit persistence](audit-persistence-settings.md).

One `ioc-operator --platform=kubernetes|docker` controller manages its authorized installation
scope. It does not require another backend service, broker, database or SCOPE/SDK discovery source.
Platform permissions, trust material, compatible adapter images and CF access for enforcement
remain installation inputs. Automatic setup does not infer arbitrary opaque application behavior
or add protocol coverage beyond the installed, qualified integrations.

## Installation input and native deployment context

The public Docker inputs are the existing application Compose context, one canonical identity
file and the installation environment. `RUNTIME_IDENTITY_FILE` selects that file;
`RUNTIME_ADAPTER=envoy|openshell` selects the supported adapter.
`shadi` is removed and must fail explicitly without fallback (ADR 0051). CF endpoint/trust, qualified images and protected installation state remain installation policy. Existing native `COMPOSE_FILE`,
`COMPOSE_PROJECT_NAME` and `COMPOSE_ENV_FILES` provide deployment context without a parallel
handwritten manifest. Local references still select exact workload owners; these are never CFN
name or URL joins.

The backend derives descriptor version, POSIX integration, gateway component name/host/port and
per-installation output paths from that context and the supported component recipe. Image, CF
and trust settings are reread from the protected environment for each authoritative Docker
command; inherited image exports must not shadow updated registry, tags or complete references.
`RUNTIME_IMAGES` is the image-policy source. The controller never implicitly pulls/builds an
unavailable artifact during apply; qualified images and tools remain installation prerequisites. Generated
enrollment state contains original input paths, not copied credentials or rendered environments.
A stable installation key is independent of MAS and member IDs. Multi-MAS enrollment updates one
protected internal manifest atomically; restart preserves the other enrolled deployments. A missing
or invalid independent environment suspends only that deployment and retains its last known scope;
it cannot imply removal or stop an unrelated MAS. Invalid shared inventory suspends the full scope.
Explicit unenrollment retires the selected installation even if its former source files disappear.
The recorded Docker daemon identity is checked before mutation, renewal and retirement. Source
policy cannot redirect the Docker client; a different engine requires deliberate state recovery.

The descriptor must not become a second configuration source. The backend rereads each protected
installation environment during authoritative resync, so supported adapter, identity-file and
native Compose input changes produce a new desired setup. Source Compose and identity contents
are also observed directly. The original native invocation is recorded by the launcher for
restart and provenance checks. Runtime labels may corroborate that binding, but cannot replace
the desired Compose context: they may not exist before creation, contain generated overrides or
omit interpolation inputs. There is no public `setup.json.sample` or owner-managed `RUNTIME_SETUP`.

## Deployment identity input

One versioned identity configuration covers one MAS and explicitly selects its logical workloads.
A controller can manage several such configurations in its installation scope.

```yaml
workspace: default
mas_id: "<existing CFN MAS ID>"
workloads:
  - workload_ref: "compose:travel-prod/service:planner-api"
    kind: agent
    agent_id: "<existing CFN agent ID>"
  - workload_ref: "compose:travel-prod/service:tools-api"
    kind: mcp_server
    mcp_server_id: "<existing CFN MCP server ID>"
external_destinations:
  - setting: AI_GATEWAY_BASE_URL
    agent_id: "<existing CFN provider agent ID>"
```

| Field | Required meaning and validation |
|---|---|
| `workspace` | Fixed `default`; omission normalizes to that value. Reject another value. No workspace UUID lookup or user-selected workspace. |
| `mas_id` | Required, nonempty canonical MAS ID supplied by the owner. Preserve exactly; do not derive it from the deployment name. |
| `workloads[].workload_ref` | Exact local object reference within adopted scope. Compose uses project/service; Kubernetes uses namespace/owner kind/owner name in the selected cluster. No fuzzy or first-match selection. |
| `workloads[].kind` | `agent` or `mcp_server`, independent of ID shape. |
| `workloads[].agent_id` | Required for a single agent. A workload has exactly one identity field. |
| `workloads[].agent_ids` | Native Compose planning and cooperative Python placement. Map at least two logical agent keys to unique canonical agent IDs. Excludes `agent_id` and `mcp_server_id`. |
| `workloads[].mcp_server_id` | Required for `mcp_server`; mutually exclusive with `agent_id`. |
| `external_destinations[]` | Optional explicit provider identity for an application connection setting (`AI_GATEWAY_BASE_URL` or `OPENAI_BASE_URL`). Its `agent_id` must not reuse a caller ID. This selects a deployment setting, never a CFN name/URL match. |

The controller records the configuration revision/content hash and selected object/owner UIDs.
An empty workload list is valid desired removal of all managed members, not an incomplete inventory.
Deleting a configuration is authoritative only when confirmed by its platform lifecycle, not by a
failed read. Deployment environments must provide one authoritative revision source: a protected
Kubernetes configuration object or a controller-readable, atomically replaced Docker configuration
file. Updates cannot be composed from partially written files or mismatched revisions.

IDs are opaque nonempty identifiers; whitespace-only or malformed local input is rejected, not
silently normalized into a different identity. Do not require a UUID shape as proof of correctness.
Duplicate references, conflicting owners or independent workload declarations claiming the same
logical identity are rejected. Platform replicas and generated wrapper/executor hosts belonging
to one declared workload intentionally share its ID. Distinct resource kinds remain distinct even
if their supplied ID strings happen to match.

The owner is responsible for the supplied IDs' existence and membership in CFN. The controller
validates local structure, scope, uniqueness and actual workload binding only. It cannot detect an
otherwise well-formed but incorrect CFN ID. `Active` must never imply registry validation.

Local object names select deployment resources; they are not compared to CFN display names.
For example, service `planner-api` can use the supplied ID for CFN agent `Trip Planner`, regardless
of either name. A local object rename requires an updated reference; it must not silently select
another workload. A replacement instance under the same declared owner retains its logical ID
only after its new physical binding is qualified.

### Native Compose platform ownership with schema v2

Omitting `platform` selects external CF. Native Docker Compose can opt into
`platform.mode: managed` with `mas.mode: register` and a managed Template CE.
The CLI owns the local platform project, credentials and binding to the
default workspace. It rejects external fabric selectors and preserves the
installation scope across restarts. This development profile uses a plaintext
CFN and a static allow or deny decision. The application retains ownership of
its Compose model and provider settings. OpenShell still requires an authenticated
gateway. See [managed and external examples](../../demos/README.md).

### Native OpenShell with schema v2

With `proxy.adapter: openshell`, the CLI maps each distinct Compose service or
Kubernetes Deployment directly to a single canonical identity. Existing IDs
and explicit registration share the native identity validation. The CLI must
reject duplicate owners, shared Python workloads and cross-adapter inputs
before registration. It must retain the adapter and Docker gateway ID in the
installation receipt and refuse conflicting lifecycle operations.

Docker consumes the private generated owner environment and canonical
identity file. The external gateway and trust material remain prerequisites.
Kubernetes consumes generated Helm values with the exact namespace, identity
source, digest-qualified client and middleware, and explicit CNI and Agent
Sandbox acknowledgements. The existing controller owns admission, sandbox
bindings, runtime grants and retirement. A schema selection cannot establish
network isolation or confer live qualification. See the
[CLI guide](../../cli/README.md#openshell-with-one-yaml) and
[scoped verification](../../scripts/integration/openshell/README.md).

### Shared Compose service identities (offline planning and CF registration)

The [version 2 CLI example](../../cli/examples/radar.yaml) groups all agents
with the same service into one canonical workload. An example binding is

```yaml
workspace: default
mas_id: radar-id
workloads:
  - workload_ref: compose:radar/service:app
    kind: agent
    agent_ids: {supervisor: id-1, researcher: id-2, analyst: id-3}
```

The revision includes the sorted key-to-ID map. Binding snapshots retain one
observed owner and the complete membership without a default `AGENT_ID`.
The Go HTTP planner can render a separate source route per agent under the
same workload SAN. The preview override contains `IOC_AGENT_ROUTES`, a JSON
map from logical key to canonical `AGENT_ID` and rewritten A2A, MCP and
provider endpoints. Shared agent destinations are ambiguous and rejected.
OpenShell and native Istio admission have no such projection.

The generated paths are selectors. A shared workload certificate proves only
the physical caller. Until a per-interaction binding is implemented, the
Docker controller refuses to activate a shared plan and revokes the prior
lease if a watched identity changes to shared membership. The CLI blocks
activation before external changes. An explicit registration can still
provision the individual logical agents. The active propagation contract
below applies to single-member workloads.

### Containerized Python gateway (cooperative)

The [workload mapping](../../cli/README.md#containerized-python-workloads) binds
a logical key to exactly one Compose service or Kubernetes Deployment.
The CLI generates one gateway input per owner. The credentials for a
service or Pod contain only that owner's keys. Each slot has its own leaf
and matching route. The application selects the active key per request.
Slot names must remain unique after ASCII case folding within each owner.
The CLI checks this before registration and the runtime checks again before
exporting keys. The MCP hostname must be a valid service reference and
cannot occupy a reserved gateway or client slot.

Compose uses a generated override and private exchange directory per service.
The CLI creates containers without starting them, records their immutable
IDs, then waits for health. An unknown or changed ID prevents adoption and
removal even when project, service and installation labels match.
Kubernetes uses the operator's explicit offline patch mode and a native
restartable `ioc-envoy` sidecar per Pod. Two init containers copy the Go filter,
shared proxy entrypoint and Wasm artifact from the standard installers. Only the stock Envoy container
mounts those two volumes. The private client volume is separate. Apply and removal use the Deployment UID and
resource version. Removal checks the projected fields for drift. The native
controllers retain the single-caller restriction. Offline patch tests cover drift
and ownership conflicts. The [live Minikube qualification](../../scripts/integration/python_cf_live/README.md#live-kubernetes-qualification)
checks two Python Deployments with an external CF, including per-Pod identity
membership, allowed and blocked calls, audit readback and removal.

### Local Python gateway (cooperative)

For a v2 host process with a list of agent names, the CLI defaults to
read-only management lookup before startup. It verifies the bound default
workspace, unique MAS name (including an optional registration UUID),
exact agent and provider membership and any MCP registration. The resulting
canonical IDs are pinned in private installation state and checked on repeat
startup. Explicit registration remains opt-in. An explicit destination list
disables all environment-based destination inference. Name resolution is a
trusted CLI setup input. The controller and per-call enforcement consume
canonical IDs. See the [compact example](../../cli/examples/compact-python.yaml).

The [local Python CLI path](../../cli/README.md#local-python-with-a-docker-gateway)
uses a separate installation and a dedicated Envoy Contrib container.
The sidecar installer supplies `ioc-proxy-entrypoint` and the Go filter.
The Wasm installer supplies the trace extension. The mounted entrypoint takes
the explicit `cooperative` argument. The baked-in native entrypoint continues
to dispatch validation and guarded Istio startup. The host
process declares a single `python:<installation>/process:app` owner and stable
logical keys. Each key is projected into its own HTTP planner source slot,
client certificate, URI SAN and outbound routes. These slots do not assert
that Docker observed separate application containers. The shared entrypoint keeps
its CA private in ephemeral container storage, maintains the activation lease
for this immutable generation and stops before leaf expiration. The CLI
exports only the client leaves, public CA, routes and their identity mapping
to the application.

The filter validates the caller certificate against the route. The application
is trusted to select its active agent. Code in that process can select another
agent's complete credentials or contact an upstream directly. This mode
therefore provides cooperative mediation of supported external calls without
the containment guarantees of protected deployments. It leaves shared
Compose activation and Kubernetes enrollment unchanged.

The [Python bindings](../../cli/README.md#one-process-with-plain-python-langchain-and-langgraph)
scope the declared key at an application function, LangChain runnable or
LangGraph node. LangChain 1.x middleware also scopes model and tool handlers.
Nested calls restore the previous task-local key. The optional HTTPX clients
use the active activity and agent for each buffered chat completion, including
when different agents share a client. The runtime does not patch global SDKs
or discover agents automatically.

For [selected internal calls](../../cli/README.md#authorize-selected-internal-python-calls),
`runtime.internal_port` enables a separate mTLS listener on the Python gateway.
The [handoff adapter](../../backend/internal/adapters/handoff) derives the caller from the verified certificate URI and resolves
the target from the same workload's declared agents. The wrapper requires an
active parent span and a distinct child activity. It calls the target only
after CF allows the pair. No function arguments or results leave the process.
Envoy continues to mediate external requests independently.

An allow returns a single-use receipt bound to the caller. Completion reports
are best effort. Failure during execution records an attempt. An outstanding
receipt expires after five minutes as unconfirmed while the gateway runs.
A missing completion never causes a retry of the function. The [live CF
test](../../scripts/integration/python_cf_live/README.md) documents identity
policy coverage, audit correlation and the RADAR bindings.

## Propagation and generated configuration

Build one immutable desired generation from the identity revision, discovered topology, compatible
integration and installation policy. All consumers receive that generation; adapters cannot perform
independent identity resolution or generate fallback aliases.

| Consumer | Generated identity/configuration |
|---|---|
| Adopted workload template or trusted wrapper | Protected logical identity metadata and supported `MAS_ID`, `AGENT_ID` or `MCP_SERVER_ID` settings; `WORKSPACE=default` where consumed. |
| Envoy + Go sidecar filter | Complete listeners, clusters/endpoints, matches/rewrites, TLS, filter composition, mounts and `SidecarSpec` with MAS/source/destination IDs and physical caller bindings. |
| OpenShell gateway, sandboxes and middleware | Native sandbox UUID-to-canonical identity mappings, inspected HTTP routes, authenticated middleware registration, workload policy, startup dependencies and bounded activation. |
| Shared mediation and audit | Exact configured logical identity envelope, separate from activity, session, transport and correlation references. |

Application code need not consume these environment variables; supported wrappers/adapters consume
the generated configuration. Injecting environment values into existing processes requires container
recreation or a Pod rollout. The applier must coordinate that replacement with adapter configuration
and traffic steering, including when the MAS was onboarded and running before proxy adoption.

The adapter obtains `mas_id` from protected deployment configuration and authenticates the caller. An app's
submitted ID/header or an untrusted label cannot claim a different identity. Each physical replica
has its own verified owner/endpoint and credential binding, even when replicas share an agent ID.

For an agent destination, copy its `agent_id` into `destination_agent_id`. For an MCP destination,
retain kind `mcp_server` internally and copy the supplied `mcp_server_id` into that existing string
field, with MCP protocol/item-kind metadata. This creates no synthetic agent registration or new
wire field. The current CFN handler forwards the value; activation still requires a qualified CE
profile that interprets it correctly. Forwarding alone does not prove support. Missing identities
or unsupported destination semantics keep the route inactive; never reuse a caller ID as a fallback
for an external LLM/provider destination.

Routes are discovered from supported deployment/application conventions. Port scans, names and
successful traffic cannot establish business permissions or missing rewrite/tool semantics. Reject
untrusted discovery targets and keep incomplete coverage explicit. No per-MAS adapter route file
is required in the supported automatic path.

A declared Envoy member without a supported route still receives its canonical identity settings
when the MAS has at least one supported connection. Kubernetes qualifies its actual installed Pod
generation through the same owner, admission, artifact and lease checks. Its coverage remains zero
with `NoSupportedMediatedConnection`, `Qualified=false` and a non-`Active` phase; a physical lease
does not establish mediated coverage. Generated empty route tables deny unclassified HTTP; only their explicit operational controls may pass without business CF. Legacy tables with omitted `unmatched_action` retain pass-through and carry no containment guarantee.
The explicit native NOA caller is an operational-only exception: its declared public POST `/ask`
and outbound POST `/ask` plus GET `/ready` controls qualify the contained routing integration.
Its coverage reports `mediated: 0, operationalOnly: true`; it does not acquire business CF semantics.
Telemetry/probes alone do not qualify an arbitrary route-free member.
An entirely route-free nonempty MAS is rejected. An empty member list remains desired removal.


## Read-only onboarding compatibility

The installed CLI's `compatibility` command checks identity or registration inputs
against rendered Compose or Kubernetes workloads. Compose resolution uses its
local configuration renderer, without contacting the daemon. Kubernetes snapshots
are supplied by the owner; the checker never reads cluster Secrets. Diagnostics
do not print connection URLs or environment values.

Candidate coverage is distinct from live qualification. Absent selected workloads,
unsupported MCP transports, unmapped Compose destinations/providers, invalid URLs,
disabled healthchecks and incompatible OpenShell settings are blockers. Missing
Kubernetes snapshots, unresolved settings, activity metadata, evidence timing,
client TLS and runtime qualification remain unknown. New configurations enable
`proxy.check_compatibility`; `proxy.application_files` also enables the check.
Blockers stop `up`, `proxy-up` and `enroll` before native or management mutation.
Controller admission and containment checks remain mandatory.

OpenShell Docker static checks include its supported Compose field set, scoped
healthy sandbox dependencies, consistent 1–64 replicas (one for MCP), local HTTP
visibility and matching MCP control/call endpoints. Image-inherited probes and
CMD-SHELL resolution remain runtime checks. Empty Helm YAML documents are ignored;
an explicitly supplied empty workload snapshot still blocks missing workloads.

## Agent bypass boundary

[ADR 0048](../decisions/0048-envoy-protected-workloads-deny-network-bypass.md) treats adopted
applications as untrusted. Generated Envoy profiles deny unmatched HTTP. Business routes admit POST
only, reject query/upgrade selectors and require their existing identity, activation and CF checks.
MCP work selects `tools/call`; only explicit initialize, initialized notification, tools/list, ping
and server/discover controls and bodyless GET/DELETE session operations skip CF. Operational
`control_routes` carry exact method/path/native cluster and optional `source_uri_san`; an unregistered
destination or different configured certificate cannot use them. They may bootstrap before a
business lease. A control path cannot shadow a business path. Controls can carry operational data;
they are not evidence of complete content mediation.

Recognized `OTLP_HTTP_ENDPOINT` exports receive only the three OTLP HTTP signal POST paths. Docker
rewrites them through the gateway and supplies standard OTel client CA/certificate/key settings.
The NOA `NOA_MODERATOR_URL` convention preserves only its public `/ask` and readiness forwarding;
native receiver controls require the ingress caller's service-account certificate. Health controls
come from exact declared HTTP probes. These integrations do not create additional canonical agents.

Production Docker Envoy adoption requires Compose with verified native env-file reference
preservation (`config --no-env-resolution`; packaged Compose v5.1.4) and replacement tags,
and Docker isolated
internal bridge support (Docker 28+; packet probe evidence here uses 29.9.3). Singleton and replicated
application processes use private bridges with IPv6 disabled and no bridge gateway. Only the
trusted gateway namespace owner and explicit trusted ingress peers may share a bridge. MCP no
longer shares the externally connected gateway namespace. The controller checks real network
objects, namespace co-tenants, forwarding/source-routing sysctls, exact memberships and restricted
application capabilities/storage before startup release and at renewal. Unsupported mounts,
privileges, networking or drift refuse activation and stop affected applications.

`RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS` is an explicit JSON installation capability, for example
`{"noa":["demo-noa-ui"]}`. It names trusted, independently owned ingress peers; it never makes another
adopted business workload trusted. The launcher captures it as `envoy_trusted_ingress_peers`.
Changing this installation policy requires reenrollment; current source connection/identity
settings retain continuous reconciliation. The NOA qualification launcher installs only the UI-to-caller capability.

Native Envoy requires the protected Istio CNI redirect, restricted Pod UID/capability/artifact
contract and a NetworkPolicy-enforcing CNI. Both directions reject opaque TCP fallbacks. Every
active HTTP forwarding manager must contain the qualified Go chain, with only pinned local Istio
health/metrics exceptions. Egress policy permits TCP subject to that interception and UDP53 only
to kube-system/kube-dns Pods. It is not a standalone TCP destination allow-list. Node-local/external
DNS, TCP DNS fallback, arbitrary UDP/QUIC and uninspectable application TLS are unsupported here.
An explicit inspected provider transport can originate verified TLS after HTTP inspection. The
Pod annotation `ioc.cisco.com/provider-tls-origination` is a JSON map from a supported provider
setting to its original HTTPS URL. Its matching application setting must use HTTP port 80 at the
same DNS host and path. The controller generates binding-owned ServiceEntry HTTP-to-TLS port
steering and a workload-scoped DestinationRule with SIMPLE TLS, exact SNI/SAN and system CA
verification. The original URL enters the physical configuration hash. Qualification requires the
active DNS cluster's exact endpoint/port, verified TLS context and active file-root SDS trust when
used by pinned Istio; warming or absent configuration cannot release the lease. Opaque application
HTTPS remains unsupported and blocked. This is TLS origination, not TLS interception. Native NOA
Envoy setup derives this declaration and HTTP application setting from the configured real HTTPS
provider; no per-owner route file is needed.
Protected filters cannot be disabled or overridden per route. Traceparent Wasm fails closed;
each active ECDS instance must resolve to the pinned module without alternate fallback code. Unknown HTTP/network/listener
extensions, UDP listeners, request mirroring and internal redirect/cluster plugins fail qualification.
A pre-existing unscoped internal mesh DestinationRule is compatible only in its minimal
certificate-bound form: exact same-namespace selected Service DNS host, one live Deployment owner,
`ISTIO_MUTUAL`, and its exact actual service-account SAN. Extra transport/routing knobs, external
or wildcard hosts, ambiguous owners and mismatched certificates cannot use this exception.
Additional selecting Egress policies are additive and fail qualification; ingress-only policies
remain independent. A status bit or an Istio REGISTRY_ONLY setting is insufficient network evidence.

The sidecar process shares one Kubernetes activation poller across HCM configurations only when
the full binding identity, epoch/generation, Pod/token/CA projection paths and resolved API server
are identical. Each HCM holds an independent reference; closing it invalidates its held admissions
without revoking siblings, and the last reference closes the poller/transport. Sharing does not
change the 30-second lease bound, API-error revocation or same-revision reactivation rejection.

The new native profile requires the [node guard](../../deployments/node-guard/README.md)
and the qualified `envoy-runtime` derivative proxy image ([ADR 0049](../decisions/0049-native-node-guard-and-proxy-startup-fencing.md)).
CNI installs/readbacks IPv4/IPv6 INPUT/OUTPUT/FORWARD fences before sandbox release and
signs an exact Pod UID/generation/netns/binary receipt. A mandatory first init rejects missing,
forged, stale or wrong-namespace proof. Transparent outbound and protected inbound access start
closed; a private trusted NET_ADMIN helper and proxy supervisor close before each proxy start,
then open only after qualifying the actual strict filters and activation/profile generation.
Only that trusted helper receives the capability; application processes cannot mount its control
socket or tools. Application socket-capable storage is unsupported. Proxy health, pinned DNS
and bounded IPv6 neighbor discovery are explicit operational capabilities.

This closes source-level startup/local-node/loopback enforcement gaps in the generated contract.
Actual Kubernetes distribution, runtime, injection, proxy restart and CNI propagation acceptance
still requires live platform evidence. Isolated Linux/veth and generated-configuration tests do
not qualify an arbitrary cluster or supply full NOA/CFN acceptance.

OpenShell's selected business groups combine native sandbox networking, exact HTTP admission
and fail-closed middleware. Source review alone is not a new live campaign.

[ADR 0051](../decisions/0051-retire-shadi-flavor-for-oss.md) removes SHADi-specific setup,
credential custody and provider mediation; those are not alternative deployment paths.

## Placement and activation

Docker uses one Envoy gateway per MAS; Kubernetes/Minikube uses an injected Istio Envoy per adopted
workload Pod. OpenShell uses native sandboxes with generated gateway/middleware resources and
qualified sandbox bindings. One installation controller manages them all, preserving per-MAS isolation. A shared
workload spanning unrelated MAS cannot be adopted without a supported distinguishing identity boundary.

The controller stages immutable workload settings, adapter configuration and credentials, verifies
matching applied-generation receipts and actual steering, then activates. No partial generation
is `Active`. Hot reload is allowed only where qualified; coordinated drain/restart is the initial
general mechanism. Unsupported application integrations stay `Pending` with an actionable reason.

Adapter replacement requires deliberate retirement and fresh qualification of the target
workload/runtime; do not infer support for arbitrary in-place Kubernetes transitions from
Docker switching evidence. Removed `shadi` inputs are invalid, not a request to convert
old hosts into Envoy or OpenShell. Namespace moves retire prior namespace bindings before
staging replacements. Docker adapter replacement remains coordinated by its installation
supervisor and scoped container recreation.

Owned component credentials use an installation-scoped signer and platform secret distribution;
an approved existing signer may be supplied, otherwise an internal CA is bootstrapped. Rotation
starts at two-thirds of credential lifetime. That signer cannot grant external CFN/upstream access.
No new certificate service is required, and private keys never appear in public configuration/status.

## Watcher and updates

Watch the identity configuration and platform events. Recheck configuration/control state every
5 seconds with up to 20% jitter; fully resync deployment inventory every 30 seconds. Coalesce events
for at most 250ms and bound platform API reads to 3 seconds. Use bounded retries and recover watch
gaps with resync. Stable desired state produces no rollout. All timings are selected defaults,
not measured SLOs; installation policy may tighten them.

| Change | Required effect |
|---|---|
| Endpoint, replica or supported route change | Generate/reconcile new physical topology while preserving declared logical IDs. |
| Agent/MCP ID changes in a valid configuration revision | Stop affected admissions, invalidate old activation/allow receipts, propagate the new ID to every consumer, then qualify and activate a new generation. |
| MAS ID changes | Retire old MAS bindings/resources safely and qualify a new generation; no rebinding by name. |
| Member/configuration removal or confirmed workload deletion | Stop affected admissions and retire owned bindings without deleting application data or exposing a bypass. |
| Invalid/unreadable input or partial platform observation | Report degraded observation; do not infer deletion or renew affected validity. |
| CFN-only change/deletion | No controller detection or automatic correction. The owner/pipeline must update deployment configuration. |
| CFN verdict/error | Apply existing enforcement behavior; never infer an identity mapping, membership proof or deletion from it. |

Each active binding has a 30-second validity lease, also bounded by credential expiry. Renew only
from a complete valid configuration read and healthy scoped platform observation without unresolved
gaps. This lease says nothing about registry freshness. Cached state cannot extend it; expiry suspends
admissions under either CF failure posture. Restart cannot reset its age. Default drain bound is
10 seconds; already-sent effects cannot be undone and business requests are not resubmitted by setup.
CFN audit availability is separate from physical admission validity: absent append receipts cannot
revoke a healthy generation or delay activation. Application/transport ownership dependencies
retain their qualification checks. Each mediated request still applies the configured failure
posture if CF cannot return a disposition. The audit queue remains asynchronous and nonblocking.

Kubernetes persists bindings/control state in `MediationBinding` and fences leaders with Leases.
The public Docker launcher runs the packaged controller on a native persistent Docker volume,
with an exclusive controller lock, atomic durable state and immutable generation directories.
It derives read-only input mounts, socket access and nonroot state ownership; Linux and Docker
Desktop use the same flow without a host Go/Cargo toolchain or storage-mode selector. The private
host locator contains no copied credentials. Enrollment and its retirement journal remain on
the native volume. Missing or corrupt enrollment cannot be recreated as an empty desired set
once the volume has been initialized. Applied receipts include installation epoch, generation and physical
instance identity. Runtime readers consume platform binding watches or an atomic read-only control
file and enforce a local generation gate; no new controller network service is introduced. Eventual
ConfigMap volume projection alone is insufficient for the validity bound.

File-based control and durable state require a coherent filesystem that preserves atomic
replacement for every writer and runtime reader. Generated state must not use Docker Desktop
host-shared bind mounts. Native checks on 2026-11-02 observed
transient `ENOENT` while atomically replacing an otherwise valid lease on a host share, including
when both writer and reader ran inside the VM. The native persistent named-volume probe completed
427 revisions in five seconds without missing reads, and a replacement container read the persisted
marker through the same daemon mountpoint. This establishes the backing-store probe, separately
from the complete controller/adapter lifecycle matrix. Runtime bind sources use that exact native
mountpoint; host shares carry original owner inputs and private, nonsecret launch metadata.
Deployments must still qualify the actual daemon and persistent filesystem; tmpfs success alone
cannot establish durability.

An actual missing observation still invalidates the lease and held ALLOW results. Do not retry
through that loss, extend cached validity, or interpret subsequent renewal as permission to release
an old result. This preserves fail-closed safety on an unqualified filesystem, while availability
remains a separate deployment qualification requirement.

Kubernetes retains cleanup protection while a remaining Pod's ReplicaSet-to-Deployment
ownership cannot be resolved. This can keep cleanup pending in that namespace until the orphan
is removed or its ownership resolves; it does not suspend another MAS's runtime grants. Pods
with resolved ownership of another Deployment do not block cleanup. Authorization and
observation failures still block cleanup.

Retirement records fence bindings/generations, not CFN UUIDs forever. Only an explicit new desired
revision can create a replacement binding, subject to full qualification. Cached old configuration
or receipts cannot resurrect retired state. Loss of durable state suspends adoption until recovery.

Historical/in-flight audit records keep the decision-time IDs. Recheck the gate before a held
request creates an upstream effect, reject pending retired allows and retain actual outcomes for
already-forwarded work. Automatic setup does not change audit delivery guarantees.

## Status and acceptance

Expose `Pending`, `Prepared`, `Active`, `Updating`, `Suspended` and `Retired` binding states with
configuration revision, desired/applied generation, platform observation freshness and coverage.
The controller reports these as status strings; they add no CFN wire enum. Distinguish missing IDs, conflicting
assignment, absent workload, unsupported route/integration, stale observation and failed apply.
Partial MAS coverage must remain visible; no payloads or credential secrets belong in diagnostics.
Audit availability remains independent of the activation grant. Status must not assert
CFN reachability without an actual observation.
Effective readiness also requires a matching, nonrevoked and unexpired runtime grant. A controller
that stops cannot update its last reported `Active` phase, but that stale phase cannot extend the
lease. Hosts may reject locally while first observing a fresh grant during rollout. Neither setup
nor those observations authorize automatic replay of a business request, and `Active` cannot
guarantee that a later permitted transport invocation succeeds.

The [ADR acceptance evidence](../decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md#acceptance-evidence)
is required for both adapters on Docker and Kubernetes. It includes two unrelated MAS, exact ID
propagation, existing-MAS adoption, zero CFN discovery calls, endpoint/scale changes, explicit ID
replacement/removal, partial apply/crash recovery, lease expiry, no-bypass retirement and immutable
audit identity. Test the lack of CFN-only deletion detection explicitly. Documentation checks alone
do not qualify runtime behavior.
