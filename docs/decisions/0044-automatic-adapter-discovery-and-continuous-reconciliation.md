# 0044 — Automatically discover and continuously reconcile Envoy and SHADi deployments

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-10-30, by Rafael Silva. Amended the same day at Rafael's request:
the deployer supplies the existing canonical MAS, agent and MCP server IDs in one deployment
identity configuration. The controller propagates those IDs to workloads and generates the complete
adapter setup from deployment discovery. It does not query CFN for identity, membership or lifecycle.
Implementation is tracked separately; this document records the selected target, not shipped behavior.

**Amendment scope — 2026-10-30:** This replaces the original management REST discovery and the
subsequent proposed CFN gRPC identity lookup. `GetMASIdentity` is withdrawn; no discovery contract
expansion or CFN team delivery is required. Automatic detection of deletions made only in CFN is
also withdrawn: the deployment owner must reflect registry changes in the identity configuration.
The original decision remains in [PR #364](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/pull/364)
and git history. At Rafael's explicit request, this amendment stays in ADR 0044.

**Input clarification — 2026-11-02, at Rafael's request:** Do not require an additional
owner-authored setup JSON. Docker uses the existing native Compose context, one canonical identity
YAML and installation environment. The launcher records that exact context; the backend derives
and reloads its protected internal descriptor. Kubernetes keeps its native identity ConfigMaps
and installation values. Generated configuration and enrollment state are implementation artifacts,
not another manual source of IDs, routes or adapter settings.

The public Docker launcher uses the packaged controller with native persistent Docker volume
storage on Linux and Docker Desktop. State, enrollment, credentials, generations and leases stay
on that volume; the host retains original authoritative inputs and private, nonsecret launch metadata.
The launcher derives mounts and socket access. No owner-written controller Compose file,
host Go/Cargo toolchain or storage-mode selector is required. Missing or corrupt durable enrollment
requires recovery; it must never become an empty desired set.

**Amends:** [0037](0037-istio-is-the-first-automatic-kubernetes-injection-substrate.md)'s
manually authored mediation profiles, individual administrator Pod approvals, existing-secret-only
integration and manual de-adoption; [0041](0041-shadi-sender-verifier-replaces-slim-relay.md)'s
operator-supplied host and route configuration becomes controller-generated trusted configuration.
Existing deployments retain their current controls until the automated replacements are qualified.

**Preserves:** [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)'s shared core,
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)'s filter composition,
[0036](0036-cfn-enforcement-contract-v1.md)'s enforcement contract and
[0043](0043-audit-persistence-destinations-and-backend-settings.md)'s audit ownership.

**Tracking:** `x0rg` covers the original document; `n0fd` covers this amendment and its
[behavioral specification](../specs/adapter-setup.md). Implementation and live qualification are tracked separately by `lqyw`.
This amendment introduces no CFN wire schema or delivery date.

> **Delivery-scope amendment — 2026-11-03:** Accepted [ADR 0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md) postpones SHADi. The SHADi host and
> route generation described here follows SHADi's later release; the Envoy scope is unchanged.
> OpenShell middleware registration is not covered by this ADR.

**Implementation note — 2026-11-09:** Docker OpenShell external attachment uses this canonical
identity/reconciliation model, with explicit native reference projection and protected owned
receipts. The [setup specification](../specs/adapter-setup.md#canonical-input-and-native-projections)
describes the implementation. Gateway registration remains governed by the pinned OpenShell
integration; local implementation does not establish live release qualification.

## Context

At decision time, the demo setup combined a resolved MAS ID with separately configured agent aliases and
route tables. The former Docker Envoy preparer replaced
`mas_id` but retained configured `source_agent_id` and `destination_agent_id`. The
SHADi setup (`shadi-credentials/setup.py`, retained in Git history) used host names as agent IDs
and explicit demo host/route lists. Configuring only `MAS_ID` cannot make all identity fields match
the existing CFN records.

Repository maintenance note (2026-10-30): the shared controller replaces the former Docker
preparers and Minikube manual profiles. Static route/host files, credential generators and
manual approval deployment paths have been removed. Current inputs and qualification boundaries
are documented in [automatic adapter setup](../specs/adapter-setup.md).

Inspection of the running NOA Docker deployment on 2026-10-30 found both UUID-based registrations
and legacy alias registrations, while the verifier used aliases. The inspected agent registrations
had no usable endpoint/provider-identity association. Names and URLs therefore cannot establish
which canonical record a workload should use. This inspection does not select or repair those IDs.
The deployer must provide the intended existing IDs; the controller must not create duplicate
registrations, merge aliases, or invent an identity from a service name.

The older IoC proxy/CASA deployment had a prior association stored in the CASA Auth Server. Its
`MultiAgentSystem` declaration carried `baseUrl` and `kubernetesWorkloadName`; the operator synchronized
that declaration and CASA looked it up by namespace plus host/workload. Application-name joins and
first-match lookups were part of that integration, not a way to infer arbitrary CFN IDs. CASA app
IDs are not CFN IDs. See the
[legacy binding storage](https://github.com/cisco-eti/ioc-ce-casa/blob/main/src/casa_auth_server/k8s/k8s_crd_service.py)
and [lookup implementation](https://github.com/cisco-eti/ioc-ce-casa/blob/main/src/casa_auth_server/k8s/repository.py).

The existing CFN enforcement handler looks up the submitted `mas_id`, selects the MAS's CE and
forwards the supplied source/destination IDs. Its `CE_INVOKED` audit carries those references;
this is not a workload resolver or proof that the supplied agents belong to the MAS. The inspected
handler requires nonempty agent IDs without verifying membership. These CFN-created CE invocation
events are distinct from proxy mediation records and the pending audit-ingestion work in ADR 0043.
See the [CFN handler](https://github.com/cisco-eti/ioc-scale-cfn-svc/blob/d7525b9bf3228b65fd37c1b39d968cce869594d3/pkg/app/grpc_enforcement.go).

Current scoped Istio adoption consumes an explicit protected profile. Deployment-time scripts
alone also leave installed adapters stale after endpoint, credential or configuration changes.
Both setup and subsequent reconciliation must use the same declared identities and discovered topology.

## Decision

Introduce a shared controller with platform discoverers and adapter renderers/appliers for
Docker/Compose and Kubernetes/Minikube. The deployer supplies existing canonical IDs once in an
authoritative deployment identity configuration. The controller binds those IDs to exact local
workload references, propagates them to supported workloads and generates Envoy + sidecar or SHADi
configuration. It watches that configuration and deployment state for subsequent changes.

The deployer does not maintain per-MAS Envoy YAML, SidecarSpec, SHADi host/route tables or duplicated
adapter identity settings. Supplying the IDs is an explicit deployment input, not identity discovery.
This applies equally to a new deployment or adoption after the MAS was already onboarded in CFN.
Adoption may require a coordinated workload rollout; it does not recreate CFN records.

### One controller, no additional external service

Implement common Go logic in `backend/internal/reconciler` and extend the existing `ioc-operator`
with `--platform=kubernetes|docker`. Kubernetes uses the existing operator deployment; Docker runs
the same controller in one container for its authorized scope. The watcher is this controller's
reconciliation loop. There is no separate backend discovery service, per-MAS controller, broker,
external registry or database, and no OXP/SDK discovery dependency.

The controller has no CFN discovery/read/validation path: no `GetMASIdentity`, management REST,
database access, background membership checks or name/URL fallback. No new CFN token or contract is
needed for setup. Platform access, trust material, adapter selection and compatible images remain
reusable installation inputs. Existing CFN access for `GetDisposition` remains necessary for normal
enforcement; its schema and authentication behavior are unchanged. Audit delivery remains ADR 0043's
separate responsibility.

The request path stays Envoy/SHADi -> shared Go mediation -> CFN. In SHADi, the authenticated host
calls the verifier, which selects MAS/agent IDs from its generated trusted registry. An ID supplied
by an application in a request cannot override that registry.

### Sources of truth and discovery boundaries

| Information | Authority |
|---|---|
| Workspace | Fixed `default`; no workspace lookup, selection or persisted UUID is required for setup. CFN supplies its workspace internally during enforcement. |
| MAS, agent and MCP server IDs | Existing CFN IDs supplied by the deployer in one versioned deployment identity configuration. The deployer owns correctness and registry membership. |
| Logical workload association | Explicit local workload reference in that configuration, resolved inside the adopted platform scope. No join to CFN display names, URLs or provider identities. |
| Instances and endpoints | Scoped Docker/Compose inventory or Kubernetes owners, Services, EndpointSlices, Pods and ServiceAccounts. |
| Protocols and routes | Existing deployment connections, supported application settings and protocol discovery; reusable installation policy supplies common defaults. |
| Physical source binding and credentials | Actual admitted workload ownership and installation trust; application claims cannot grant an identity. |
| Runtime defaults and compatibility | Installation policy: CF/journal endpoints, limits, failure posture, credential references and qualified versions. |
| Per-call disposition | Existing CFN `GetDisposition` and its selected CEs. |

Discovery must use deployment descriptions and declared connections, not a new handwritten adapter
route file. A running container or port alone cannot reveal an agent role, rewrite rule, valid tool
set or caller identity. Missing or ambiguous routing/integration information leaves the affected
binding `Pending`. Supporting another application convention can require a reusable discoverer;
this design does not infer arbitrary opaque applications.

Validate advertised discovery destinations against adopted scope and approved external-service
policy. Bound discovery reads, do not follow arbitrary URLs or execute discovered templates, and
read only necessary settings without copying secrets into inventory or status. Transport eligibility
is not an all-to-all permission graph or learned authorization: CFN still decides each call.
OXP, Observe SDK data and traces are not setup inputs. Existing activity evidence rules are unchanged.

```mermaid
flowchart TB
    U["Deployer: canonical MAS, agent and MCP IDs"] --> I["Versioned deployment identity configuration"]
    I --> R["Shared controller and watcher"]
    D["Docker / Compose or Kubernetes inventory and connections"] --> R
    P["Installation scope, runtime policy and PKI"] --> R
    R <--> S["Durable bindings, generations and retirement records"]
    R --> G["Validated desired generation"]
    G --> W["Workload metadata and supported environment settings"]
    G --> E["Generated Envoy + SidecarSpec + steering"]
    G --> H["Generated SHADi hosts + verifier + steering"]
    E --> M["Shared Go mediation core"]
    H --> M
    M --> F["Existing CFN GetDisposition"]
    M -.-> A["Existing audit path, CFN ingestion pending"]
    W -.-> V["Applied generation and physical binding checks"]
    E -.-> V
    H -.-> V
    V --> R
```

The controller is not a policy engine, CE orchestrator or audit database. Its state is deployment
metadata, persisted through the platform; it does not require production proxy-debug PostgreSQL or UI.

### Declarative identity input and workload propagation

The [adapter setup specification](../specs/adapter-setup.md) defines the selected input and lifecycle.
This illustrative target format is not a shipped CLI or CRD:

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
```

The Compose reference selects an exact project/service in the authorized Docker installation.
Kubernetes uses namespace, owning workload kind and name, scoped to the selected cluster; physical
UIDs are recorded when binding actual instances. These are local object selectors, not CFN names.
The MAS may be named `Holiday Assistant` and the agent `Trip Planner` in CFN while the deployed
service is `planner-api`. Only the supplied canonical IDs enter the generated identity envelope.

Validate required IDs, resource kind, unique workload selection, conflicting assignments, ownership
and compatible integration locally. Preserve IDs exactly; do not generate substitutes or infer
resource type from UUID shape. The controller cannot verify CFN existence or membership without a
CFN lookup. `Active` therefore means the declared binding is installed and qualified, not that the
registry has been checked. Incorrect supplied IDs require correction at the deployment source.

The controller attaches the logical IDs to protected workload templates/metadata and supported
runtime settings (`MAS_ID`, `AGENT_ID` or `MCP_SERVER_ID`). It injects `WORKSPACE=default` only where
the integration consumes it. Applications need not interpret these variables themselves; the
trusted wrapper/host and adapter configuration consume the same generation. Existing containers
may need recreation and Pods a rolling replacement to receive environment changes. Untrusted
labels, request headers or self-asserted IDs cannot change the declared binding.

All replicas of one declared logical workload share its canonical ID. Each physical instance has
its own qualified owner/endpoint and credential binding; a wrapper/executor is not a new logical
agent merely because it is another process. Explicitly grouped replicas/hosts may share an ID;
independent workload declarations must not accidentally claim the same logical identity.

An agent destination uses the supplied `agent_id`; an MCP destination retains kind `mcp_server`
and the supplied `mcp_server_id`. The selected representation uses that exact MCP ID in the existing
`destination_agent_id` string field, preserving MCP protocol/item-kind metadata and not creating a
shadow agent. The inspected CFN handler forwards this field unchanged; that alone does not prove CE
interpretation. Qualify the deployed MCP profile against the existing CE contract before activating
it. An unsupported profile or destination with no supplied identity stays inactive; do not substitute
the source agent ID for an external LLM/provider destination. No discovery RPC is required for this
compatibility check or for configuration generation.

Persist the declared association and input revision before activation. Endpoints, replica counts
and display names never change canonical IDs. An identity replacement requires an explicit new
configuration revision, followed by the coordinated update below. The same immutable identity
envelope reaches disposition and final audit; correlation IDs remain separate.

### Generate the complete adapter setup

Both renderers consume one normalized desired generation, including provenance, canonical IDs,
instance bindings, topology, supported coverage, credentials by reference, runtime settings and
qualified versions. They must not resolve identities independently. Join the declared identity configuration
with the platform inventory. A deployment route change triggers a new generation even when the
declared IDs are unchanged. Neither renderer queries CFN for setup.

This includes the complete equivalent of the former static `envoy.yaml` and
`sidecar-spec.yaml` (retained in Git history), not only
`MAS_ID` substitution. Listeners, virtual hosts, clusters/endpoints, route matches, path/host
rewrites, upstream/downstream TLS, timeouts, Wasm/Go/router placement, plugin paths and logging
configuration are generated from the same snapshot. Existing application/provider settings supply
the external gateway address and path; NOA-specific names and `${GATEWAY_*}` substitution scripts
are not copied into the generic controller. An operator never maintains a per-MAS `envoy.yaml`.

| Setup area | Envoy + sidecar | SHADi |
|---|---|---|
| Identity | `SidecarSpec` MAS/source/destination IDs; authenticated URI SAN or qualified protected local-workload binding | Verifier host registry mapping authenticated host identity to MAS/agent; DID/SLIM names remain transport identifiers |
| Routes | Listeners, clusters, paths/rewrites, upstream TLS names, exact route selection, protocol/item kind and activity-context profile | Allowed source/destination entries, protocol and supported tool constraints; receiver membership and endpoint mapping |
| Runtime | Shared CF/journal endpoints, deadlines, failure posture, capture/redaction/size limits and credentials | Same shared settings, plus verifier address, host authorization URL, queue/deadline and transport settings |
| Artifacts and mounts | Qualified Envoy/Go/Wasm combination, correct filter order, generated configuration, credential and journal mounts | Qualified host/verifier/SLIM combination, per-host `host.json`, peer/preconnect/listen settings, credentials, IPC sockets and mounts |
| Application integration | Transparent Istio steering/injection on Kubernetes; generated connection overrides in supported Docker profiles; backend exposure controls | Host role, executor URL or supported IPC integration, receiver startup/readiness and application connection steering |
| Lifecycle | Verify actual installed configuration and source binding; reload only where supported, otherwise drain and roll | Coordinate host/verifier/peer configuration and credential changes; drain/restart components that load configuration at boot |

### Instance topology and isolation

| Platform/adapter | Selected deployment topology |
|---|---|
| Docker Envoy | One gateway deployment per MAS, containing Envoy and the Go sidecar filter; separate generated configuration, credentials and owned network attachments for each MAS. |
| Kubernetes/Minikube Envoy | One injected Istio Envoy per adopted workload Pod; replicas each have their own sidecar and physical identity, while sharing their logical agent ID. No additional central gateway is required. |
| SHADi on either platform | One verifier deployment per MAS and trusted hosts for the supported application/executor instances. Multiple hosts can map to one registered logical agent. |
| Controller | One controller deployment per authorized installation scope, managing multiple MAS. Data-plane instances are created and reconciled automatically. |

Do not use one Envoy gateway or verifier shared by all MAS as the default. Per-MAS Docker gateways
contain configuration changes, credentials and restart failures within that MAS, at the cost of
additional processes. Kubernetes keeps the existing transparent per-workload topology instead of
introducing central routing. Scaling replicas preserves these isolation boundaries; it does not
merge MAS. Controller state/configuration paths and owned resources are keyed by persisted MAS ID,
not a display name. Container-local listeners can reuse ports; published ingress addresses, when
needed by the deployment, are allocated without host-port collisions.

Each route still binds the authenticated physical source to its exact logical agent; a per-MAS
gateway does not make all callers in that MAS interchangeable. A Kubernetes workload shared by
unrelated MAS is outside automatic adoption unless its supported identity boundary can distinguish
them; do not guess a MAS from request content. Generate only declared supported connections, and
do not create cross-MAS access merely because two managed instances share a controller.

```mermaid
flowchart TB
    C["One controller for the installation"]
    C -->|"Generate and reconcile"| EA
    C -->|"Generate and reconcile"| EB
    C -->|"Generate and reconcile"| SV
    subgraph MA["Docker MAS A"]
        AA["Agents A"] --> EA["Envoy A + Go filter"]
        EA --> TA["Configured destinations A"]
    end
    subgraph MB["Docker MAS B"]
        AB["Agents B"] --> EB["Envoy B + Go filter"]
        EB --> TB["Configured destinations B"]
    end
    subgraph MS["MAS using SHADi"]
        H["Trusted sender hosts"] -->|"Authorize"| SV["Verifier for this MAS"]
        H -->|"Send only after allow"| P["Trusted peer hosts"]
    end
    EA --> CF["Existing CFN enforcement"]
    EB --> CF
    SV --> CF
```

Generating adapter configuration without putting application traffic through it is incomplete.
The applier must establish and verify the supported traffic path before reporting `Active`.
Docker setup runs within an authorized Compose/deployment lifecycle; it may create or recreate
owned components and apply generated connection settings. Kubernetes reconciles scoped resources
through the operator, retaining ownership checks, Istio compatibility and narrow selectors.
Neither path may silently leave a configured business route using a direct bypass during cutover.

The Kubernetes Envoy path preserves ADR 0037's unchanged application destination addressing:
the controller configures transparent Istio interception, not application endpoint rewrites.
Docker profiles may generate application connection overrides as part of deployment; their
ownership, cutover and restoration must be verified. This distinction does not change logical
CFN identities or turn a gateway endpoint into the intended destination identity.

For protected Kubernetes outbound identity, the replacement for manual approval is a
trusted controller that validates **each actual admitted Pod**, its owner chain, ServiceAccount,
projected Pod UID, addresses, installed configuration and physical-origin binding. Replacement
Pods do not inherit approval by label or name. Failed validation leaves them unqualified. Inbound
SAN and destination TLS requirements remain. Automation must qualify this control before replacing
ADR 0037's administrator approval; it is not removal of that control.

Credential issuance/rotation uses the installation's trust and secret distribution. For credentials
between controller-owned hosts, verifiers and journal writers, use an installation-scoped signer
held only by the controller: a Kubernetes Secret or Docker secret backed by the installation's
durable storage. The installation can supply an existing approved signer; otherwise bootstrap a
private CA for those internal connections and distribute its trust only to the owned components.
Issue per-instance credentials and rotate at two-thirds of their validity, verifying replacement
readiness before retiring the old credential. A root rollover follows the same staged generation
process. SHADi signing identities and peer membership are generated and reconciled alongside these
bindings. No separate certificate service is required.

The internal signer cannot grant access to CFN or external upstreams: their existing trust roots
and installation access credentials remain authoritative. An environment that disallows an
installation CA supplies its approved signer at installation, not per MAS. This extends ADR 0037's
existing-secret-only integration. No private key appears in public configuration, hash diagnostics
or controller status, and a controller state backup must protect signer material separately.

SHADi still requires a compatible trusted host/executor or IPC integration. Discovery cannot
convert an arbitrary HTTP application into a native SLIM participant. A2A sender authorization,
experimental native MCP and Envoy HTTP mediation retain their distinct qualification boundaries.
Do not claim SHADi LLM coverage, universal HTTPS interception or native MCP production support.
Report discovered, mediated, unsupported and blocked coverage separately; a deployment requiring
an unsupported route is not fully `Active`. Independent qualified bindings may remain active.

```mermaid
sequenceDiagram
    participant U as Deployment owner
    participant P as Deployment platform
    participant R as Controller and watcher
    participant A as Workload and adapter appliers
    participant V as Installed runtime
    U->>P: Identity configuration with MAS and member IDs
    P->>R: Configuration revision, workload inventory and connections
    R->>R: Validate local associations, topology and supported coverage
    alt Missing, conflicting or unsupported input
        R-->>P: Pending with reason, no activation
    else Complete desired generation
        R->>R: Persist binding and immutable generation
        R->>A: Propagate workload IDs and generate full adapter setup
        A->>V: Stage credentials, settings and steering with admissions held
        V-->>R: Applied generation, physical binding and readiness evidence
        R->>R: Recheck current configuration and deployment observation
        R->>A: Activate generation and issue bounded validity
        A-->>P: Active coverage and conditions
    end
    loop Events and periodic resynchronization
        P-->>R: Identity configuration, endpoint or credential change
        R->>R: Compare desired and installed state
        R->>A: No-op, coordinated update, suspend or retire
    end
```

### Continuous reconciliation and safe activation

Read a complete identity configuration and platform inventory at startup. Watch configuration
revisions and Docker events or Kubernetes watches. Recheck configuration/control state every
5 seconds with up to 20% jitter; perform a full platform resynchronization every 30 seconds.
Coalesce bursts for at most 250ms and bound platform API reads to 3 seconds, with bounded retry.
Events are hints; a missed event or restart must converge through resynchronization. No CFN polling,
changefeed or management notification is used. Unchanged IDs must not suppress endpoint updates.

For each binding:

1. Observe the complete configuration revision, platform inventory, credentials and installed state.
2. Validate locally and record input revisions/fingerprints; reject partial or conflicting inputs.
3. Compare the desired generation with the applied one. Stable inputs produce a no-op.
4. Render an immutable candidate and validate IDs, routes, source binding, coverage and compatibility.
5. Apply owned changes with affected admissions held. Use acknowledged reload only where qualified;
   otherwise drain and coordinate workload/adapter replacement.
6. Verify matching applied receipts and actual traffic steering. Recheck that no newer desired
   revision or revocation invalidates the candidate, then activate and record its receipt.

This is a coordinated transition, not a transaction across all containers and platform resources.
Partial application cannot become `Active`. For an explicit identity replacement or removal, stop
new affected admissions on observing the valid desired revision and invalidate the old generation;
do not keep using an old ID while the replacement is prepared. An unrelated endpoint update may
retain a still-valid serving generation where safe. Rollback cannot restore a retired generation,
revoked identity assignment or expired credential. Never overwrite unrelated application fields.

Persist associations, input revisions, desired/applied generations, ownership, activation receipts
and retirement records. Kubernetes extends `MediationBinding` and uses Lease-based leader election.
Docker uses an exclusive controller file lock and an fsync/atomic-rename journal in a persistent
volume, with immutable generation directories. No additional database is deployed. Appliers reject
older controller epochs/generations. On restart, inspect actual runtime state and current desired
configuration before issuing fresh validity. Loss of durable state suspends adoption until recovery;
it must not erase retirement history or let cached receipts reactivate old configurations.

Retirement records fence old bindings and generations; they are not CFN identity-deletion records
or a permanent blacklist of a UUID. A later explicit deployment revision can create a new binding,
with a new generation and full qualification, even if an ID is reused. Stale configuration and
receipts alone cannot recreate it. Keep this history for the installation's lifetime.

Automatically managed runtime settings have one owner: installation policy and the declared
configuration. Independent process-local writes to those fields are drift. Reconciliation respects
ADR 0043's validation and per-append audit setting snapshots; coordinating runtime instances is new
controller work, not a consistency guarantee already provided by the current Settings API.

### Change and failure behavior

| Observed change | Required behavior |
|---|---|
| Endpoint, path or supported tool set changes | Revalidate routes and trust targets, remove obsolete access and install a verified generation. No implicit widening of tool permissions. |
| Restart, scale or reschedule | Keep declared logical IDs; qualify each replacement physical instance and update endpoints/credentials. |
| Explicit agent/MCP ID replacement | Revoke the affected old generation, propagate the new ID to workloads and adapters, then qualify and activate together. Preserve historical IDs. |
| Explicit MAS ID replacement | Retire old MAS bindings, drain affected traffic and qualify a new MAS generation/resources. No rebinding by display name. |
| Removal from the identity configuration or deployment | Stop affected admissions, retire owned bindings and clean up without opening a bypass. Application data remains untouched. |
| ID changed/deleted only in CFN | Not observed by this controller. The deployment owner must update/remove its configuration. No automatic registry revocation guarantee. |
| Credential rotation/expiry | Stage replacements, qualify them, revoke old trust and suspend if no valid credential remains. |
| Qualified runtime policy/version change | Use coordinated rollout; never upgrade automatically to arbitrary `latest` images. |
| Invalid/incomplete/unreadable configuration or lost platform observation | Report the reason; do not infer deletion from a failed read. Do not renew affected validity until inputs can be verified. |
| CFN enforcement failure | Existing per-call contract/failure posture applies. Do not change IDs, infer deletion or create a retirement record from a disposition/error. |
| Apply failure or controller crash | Reject partial activation and recover using durable state and fencing. Unrenewed validity expires at the data-plane boundary. |

A removal requires a valid complete desired revision or confirmed platform removal, not an API
error or partial inventory. The controller never creates/deletes CFN registrations. CFN success is
also not proof of agent membership. This is the explicit trade-off of removing CFN discovery:
configuration updates can revoke local bindings, but the controller cannot react to a registry-only
change it never receives. Registry updates must be paired with deployment configuration changes by
the owner or its existing deployment pipeline; this ADR adds no required registry-sync service.

Retirement must not reopen an unmediated path. Keep deny/steering protection while removing obsolete
routes, credentials and adapter components. Retain a quiescent guard if removing a component would
expose its backend. Explicit de-adoption is a separate operation with documented loss of mediation;
removing an identity entry alone does not authorize bypass or deletion of the application/data.

Every active binding has a 30-second runtime validity lease, bounded further by credential expiry.
This proves recent observation of deployment configuration and physical bindings, **not** CFN
existence or membership. Renew only after a complete valid configuration read and a healthy scoped
platform observation stream/resync with no unresolved gaps. Disconnects or partial reads do not
extend validity. A cached generation can serve only until its existing lease expires. At expiry,
suspend affected admissions under either CF failure posture; this local control-state failure is
not a CF timeout eligible for fail-open. A restart cannot reset lease age. Use monotonic elapsed-time
checks within each instance; the default drain bound is 10 seconds. These are selected defaults,
not measured production SLOs, and installation policy may tighten them.

Docker publishes epoch, generation, revocation and absolute validity in an atomic control-state
file on a controller-writable, runtime-read-only volume. Kubernetes publishes them on the binding
resource; in-process Go filter/verifier and trusted-host readers watch that resource through the
existing platform API with narrow access. Do not rely on eventual projected-ConfigMap refresh for
the lease bound. Readers resync after gaps, update a local gate and cannot renew it by rereading an
old value. Business requests check that gate without discovery/network reads. Runtime enforcement
of these gates is implementation work; it needs no new controller HTTP/gRPC or lease service.

In-flight work retains its decision-time identity/configuration snapshot for the final audit.
Before a held request causes an upstream effect, recheck its generation and lease. A retired
assignment invalidates pending allows. Cancel pending work and bound draining; already-sent effects
cannot be undone or relabeled. Do not automatically resubmit business requests during rollout.
This ADR does not add guaranteed audit delivery.

```mermaid
stateDiagram-v2
    [*] --> Discovered
    Discovered --> Pending: Validate declared IDs, routes and trust
    Pending --> Prepared: Complete validated generation
    Prepared --> Active: Applied and verified, lease valid
    Prepared --> Suspended: Partial apply or observation lost
    Active --> Updating: Desired configuration or deployment changed
    Updating --> Active: New generation verified
    Updating --> Suspended: No valid serving generation
    Active --> Suspended: Assignment revoked or validity expired
    Suspended --> Pending: Valid desired configuration and platform observation
    Pending --> Retired: Explicit removal
    Prepared --> Retired: Removal and safe retirement
    Updating --> Retired: Removal and safe retirement
    Active --> Retired: Suspend admissions and retire safely
    Suspended --> Retired: Removal and safe retirement
    Retired --> Discovered: Explicit new revision and new binding generation
```

These are selected per-binding states, not shipped API enum values. Status exposes desired/applied
generation, configuration revision, platform freshness, coverage and actionable reasons. Aggregate
MAS health must expose partial coverage. No payloads or credential material belong in status/events.

## Alternatives considered

| Alternative | Reason for not selecting it |
|---|---|
| Copy IDs into each adapter or extend NOA setup scripts | Duplicates inputs and retains demo topology. Selected input supplies IDs once; the controller generates every consumer. |
| Supply only `MAS_ID` | Does not identify which agent/MCP each workload represents. |
| Resolve through CFN REST or a new `GetMASIdentity` RPC | Withdrawn by the owner in favor of explicit deployment identity. Adds registry integration and cannot invent a missing workload association. |
| Match CFN names, URLs or Observe/OXP/SDK references | Ambiguous, incomplete or not authoritative. Exact local object selection is not cross-catalog identity matching. |
| Validate membership through `GetDisposition` | The current handler forwards submitted member IDs; a verdict is not a discovery or registry-validation contract. |
| Separate setup logic per adapter | Can assign different identities and topology to the same workload. |
| Watch CFN storage directly | Adds storage coupling and violates the selected no-registry-read boundary. |
| One-time setup or events without full resync | Leaves configuration stale after missed events, restarts or identity changes. |

## Consequences and implementation scope

Both adapters use the same declared canonical identities and receive complete generated setup.
The association is deterministic without CFN name matching or an additional external contract.
The deployer takes responsibility for correct IDs and keeping configuration aligned with CFN.
Incorrect membership cannot be detected locally; CFN-only deletion is outside controller visibility.

Implementation extends `ioc-operator`, adds shared state/reconciliation, two platform clients,
workload ID propagation, two adapter renderers/appliers, credentials and runtime generation gates.
Initial changes use coordinated restart unless a reload path is already supported and qualified.
Receipts include installation epoch, generation hash and physical instance identity. Activation
requires matching affected workload/host/filter/verifier receipts and steering evidence.

Implementation now includes the shared Docker supervisor, both adapter renderers/materializers,
Kubernetes canonical reconciliation and runtime gates. The complete live acceptance matrix for
the rebuilt images remains to be qualified under `lqyw`. The installation environment, identity template and
controller belong to the existing Compose deployment. Its versioned descriptor is internal generated
state; no separate deployment stack or owner-authored setup JSON is required.
No CFN discovery contract, token acquisition,
team request or new standalone service is pending for this setup design. Existing platform access,
qualified adapter integrations and runtime enforcement/transport dependencies still apply. Unsupported
protocols or incomplete deployment facts have explicit inactive status; automatic setup does not
expand mediation coverage. CFN audit ingestion remains separate ADR 0043 work and does not gate setup.

## Acceptance evidence

Qualify both adapters on Docker/Compose and Kubernetes/Minikube within their supported coverage:

1. Set up NOA and an unrelated MAS using declared IDs, existing deployment connections and reusable
   installation policy. Verify no CFN registry/read/validation calls or new discovery RPCs occur
   during startup or updates; the existing enforcement path remains unchanged.
2. Inspect generated workload settings, full Envoy/SidecarSpec and SHADi host/verifier setup. Prove
   exact MAS/source/destination IDs reach dispositions and final records without handwritten adapter
   route files or duplicate ID inputs. Also adopt a previously running, already-onboarded MAS.
3. Test missing/conflicting IDs, invalid kinds, duplicate/ambiguous local selectors and unauthorized
   workloads. Keep affected bindings inactive. Different CFN/deployment names and equal display names
   must not influence association. Correct-looking IDs for the wrong registry member must not be
   falsely reported as registry-validated. Qualify MCP interpretation through the existing CE path.
4. Change endpoints, paths/tools and settings; restart/scale workloads and rotate credentials while
   IDs stay fixed. Verify convergence, physical qualification, no-op reconciliation and coverage.
5. Explicitly replace/remove MAS, agent and MCP IDs in configuration. Verify coordinated propagation,
   bounded admission shutdown, preserved audit identity, cleanup without bypass and generation fencing
   across restart. A new explicit revision must be required to adopt a retired binding again.
6. In a disposable qualification fixture, change/delete a record only in CFN. Verify the controller
   makes no registry query and claims no automatic detection. Then update deployment configuration
   and verify local revocation. Disposition errors must not become inferred deletion events.
7. Lose configuration/platform access, omit events and return partial inventories. Verify bounded
   stale operation, expiry with the controller down, resync recovery and no false removals.
8. Interrupt each rollout stage, run competing reconcilers and hold concurrent requests during an
   update. Verify fencing, no partial activation, no use of pending retired allows and immutable
   decision-time audit IDs. Independently verify execution counts and report audit-delivery limits.

Documentation checks validate consistency and diagrams only. They do not establish this runtime
acceptance evidence.
