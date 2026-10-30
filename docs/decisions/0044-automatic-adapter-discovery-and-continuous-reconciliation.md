# 0044 — Automatically discover and continuously reconcile Envoy and SHADi deployments

**Status:** Accepted — 2026-10-30, by Rafael Silva: discover existing CFN records and automate the
complete adapter setup and lifecycle. This is the final design decision; implementation and runtime
qualification remain separate and are not claimed by this document.
**Amends:** [0037](0037-istio-is-the-first-automatic-kubernetes-injection-substrate.md)'s
manually authored mediation profiles, individual administrator Pod approvals, existing-secret-only
integration and manual de-adoption; [0041](0041-shadi-sender-verifier-replaces-slim-relay.md)'s
operator-supplied host and route configuration becomes controller-generated trusted configuration.
Existing deployments retain their current controls until the automated replacements are qualified.
**Preserves:** [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)'s shared core,
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)'s filter composition,
[0036](0036-cfn-enforcement-contract-v1.md)'s enforcement contract and
[0043](0043-audit-persistence-destinations-and-backend-settings.md)'s audit ownership.
**Tracking:** `x0rg` covers this document only. This ADR does not implement or qualify the controller,
change CFN or its wire schema, or add a delivery commitment to [0035](0035-proposed-delivery-sequencing.md).
**Scope clarification:** CFN registration already exists. The controller reads it; it does not
create, update or delete MAS/agent records, bind workspaces or select Cognition Engines.

## Context

The current demo setup combines a resolved MAS ID with separately configured agent aliases and
route tables. The [Envoy setup](../../demos/docker-compose/noa/envoy-setup/config/prepare.py) replaces
`mas_id` but retains configured `source_agent_id` and `destination_agent_id`. The
[SHADi setup](../../demos/docker-compose/noa/shadi-credentials/setup.py) uses host names as agent IDs
and explicit demo host/route lists. The [bootstrap](../../demos/docker-compose/noa/bootstrap/bootstrap.py)
compares supplied agent IDs when registering missing agents; a display-name alias is not a reliable
way to reuse an existing CFN agent UUID. Configuring only `MAS_ID` cannot establish consistent
identity in disposition requests and the records eventually published to CFN.

The inspected NOA deployment illustrates the problem; its service names, fixed routes and setup
scripts must not become the generic discovery contract. The older IoC proxy/CASA deployment
associated declared MAS applications with Kubernetes workloads and endpoints before resolving
registered identities. Retain that separation between deployment provenance, runtime addresses
and registered identity; do not reuse an old registry's IDs as CFN IDs.

Automatic Kubernetes injection already has a scoped implementation under ADR 0037. It consumes
an explicit protected profile, rather than deriving all identities and routes. A deployment-time
script alone would also leave a running adapter stale after an agent, endpoint or MAS changes.

## Decision

Introduce a shared discovery and reconciliation control plane with platform-specific discoverers
and adapter-specific renderers/appliers. It performs initial setup and continuously brings the
installed configuration into agreement with authoritative management and deployment state.
The first targets are Docker/Compose and Kubernetes/Minikube, for both Envoy + sidecar and SHADi.
The existing scoped Istio operator is the starting point for Kubernetes application, not a second
independent writer of the same resources.

No per-MAS adapter file, copied UUID, handwritten route table, certificate binding or NOA-specific
setup script is required in the supported automatic path. A platform installation still supplies
management access, trust roots/issuer integration, adoption scope, adapter selection and a qualified
release/runtime policy. These reusable installation inputs are distinct from per-agent setup.
Automatic adapter adoption is restricted to that authorized scope; discovery does not adopt every
container or namespace it can see.

### One controller, no additional external service

Implement the common Go logic in `backend/internal/reconciler`, with platform discovery clients and
Envoy/SHADi configuration renderers and appliers. Run it through the existing `ioc-operator` binary,
extended with `--platform=kubernetes|docker`. Kubernetes uses the existing operator deployment;
Docker runs the same controller in one container for its authorized deployment scope. There is no
new controller per MAS, separate discovery API, message broker, external registry, database service
or OXP/SDK dependency. The watcher is the controller's long-running reconciliation loop.

The controller polls existing CF management endpoints. It does not wait for a CFN changefeed,
idempotency API, new identity fields or enforcement protobuf changes. Its durable mapping, generated
configuration and runtime validity checks belong to this repository. New internal code is required;
the existing components do not already implement this design.

The request path stays Envoy/SHADi -> shared Go mediation -> CFN. In SHADi, the authenticated host
calls the Go verifier; the verifier resolves MAS/agent IDs from its trusted host registry and sends
them to CFN. The controller generates that registry. The host does not become authoritative by
asserting a `mas_id` in a request.

### Sources of truth and discovery boundaries

| Information | Authority and resolution |
|---|---|
| Workspace | CFN's fixed `default` workspace; resolve its persisted ID through management. Do not hardcode a UUID or ask each MAS to select a workspace. |
| MAS and agent IDs | CFN-backed management API and its persisted records. Never generate local substitutes or derive IDs from names, URLs, traces or DIDs. |
| Logical MAS/application association | Existing deployment ownership/topology plus durable, controller-recorded provenance associated with the CFN entities. |
| Workload instances and reachable endpoints | Docker/Compose inventory or Kubernetes owners, Services, EndpointSlices, Pods and ServiceAccounts, within scope. |
| Protocol, capabilities and eligible routes | Supported deployment metadata/application connection settings and supported protocol discovery, such as A2A cards or MCP capabilities. Validate against trusted scope and the adapter's supported profile. |
| Credentials and physical source binding | Platform PKI/workload identity and the actual admitted workload instance; never an application-supplied agent ID. |
| Runtime defaults and release compatibility | Reusable installation policy: CF/journal endpoints, limits, failure posture, credential references and qualified artifact versions. |
| Per-call disposition | CFN and its selected Cognition Engines, through the existing shared mediation core. |

Management is accessed through supported authenticated, read-only APIs, not by giving the controller
direct database access. A CFN management identity or deletion overrides a cached mapping. Runtime endpoint
changes cannot rename that identity. Conflicting authoritative inputs stop the affected binding;
the controller does not silently pick whichever source was most recently observed.

Discovery uses existing deployment descriptions and declared connections; it must not introduce a
new handwritten topology file disguised as automatic setup. Supported discoverers may interpret
documented application settings and advertised protocol metadata. A port number or a running
container alone does not reveal an agent role, HTTP rewrite, valid tool set or caller identity.
Absent or ambiguous information produces `Pending` with a specific reason and no activation.
Supporting a new application convention can require a reusable discoverer or host integration;
this ADR does not promise inference of arbitrary applications.

An advertised endpoint is not a trust grant. Validate discovery destinations against the adopted
scope and approved external-service policy; bound discovery calls and do not follow arbitrary
advertised URLs or turn discovered data into executable templates. Read only the workload settings
needed for association and routing; do not copy secret values into the inventory or diagnostics.

Route discovery establishes which supported traffic can be mediated. It neither creates an
all-to-all business permission graph nor learns authorization from observed successful traffic.
Transport eligibility and per-call CFN authorization remain separate. OXP, Observe SDK data and
session traces are **not setup/discovery dependencies**. Existing per-request activity correlation
and evidence requirements remain unchanged.

```mermaid
flowchart TB
    D["Docker / Compose inventory"] --> R["Shared resolver and reconciler"]
    K["Kubernetes inventory and existing MAS declarations"] --> R
    P["Scoped deployment metadata and protocol discovery"] --> R
    I["Installation scope, runtime policy and PKI"] --> R
    C["Existing CFN records: default workspace, IDs and lifecycle"] -->|"Read-only polling"| R
    R <--> S["Durable associations, generations and tombstones"]
    R --> G["Validated immutable desired generation"]
    G --> E["Envoy renderer and applier"]
    G --> H["SHADi renderer and applier"]
    E --> ES["Envoy + Go sidecar filter + traffic steering"]
    H --> HS["Trusted hosts + sender verifier + traffic steering"]
    ES --> M["Shared Go mediation core"]
    HS --> M
    M --> F["CFN GetDisposition"]
    M -.-> A["Existing asynchronous audit path; CFN ingestion pending"]
    ES -.-> V["Applied-generation and readiness verification"]
    HS -.-> V
    V --> R
```

The controller is not a request-path policy engine, CE orchestrator or audit database. Durable
controller state is deployment metadata, stored through the platform's controller persistence
mechanism; it does not require the local proxy-debug PostgreSQL or Explorer UI in production.

### Read existing records and resolve the binding deterministically

Use the existing management API surface, with `/api/workspaces/{workspace_id}/multi-agentic-systems`
abbreviated below as `MAS collection`:

| Read | Purpose |
|---|---|
| `GET /api/workspaces` | Select the fixed default workspace (`Default Workspace` in the current API) and verify its CFN association; never rebind it. |
| `GET MAS collection` | Read the registered MAS, agent and MCP definitions in scope. |
| `GET MAS collection/{mas_id}` | Verify the exact identity and its current members; confirm deletion with correctly scoped access. |

The existing management response includes MAS `id`, agents' `agent_id`, `name`, `url`, `identity`
and `config`, plus MCP servers' `id`, `name`, `transport`, `config` and tools. These fields already
exist in the [management schemas](https://github.com/cisco-eti/ioc-scale-cf-mgmt-svc/blob/4618800217c05058028ddaa9c6ec47a45dffc394/src/server/schemas/multi_agentic_system.py)
and [read endpoints](https://github.com/cisco-eti/ioc-scale-cf-mgmt-svc/blob/4618800217c05058028ddaa9c6ec47a45dffc394/src/server/api/endpoints/multi_agentic_system.py).
Read the collection and details; no new query API or CFN schema is needed.

Build a logical deployment/application key from the installation identity, authorized deployment
owner and logical service/application name. Docker uses the Compose project and service ownership;
Kubernetes uses the namespace, MAS/application declaration and owning workload. Runtime container
IDs, Pod UIDs, IPs, certificate serials and SLIM DIDs remain instance bindings.

Resolve in this order, requiring exactly one consistent result:

1. Revalidate the controller's persisted deployment-to-CFN association if one exists.
2. Match existing registry `identity`/`config` provenance or a declared endpoint to the trusted
   deployment inventory. Do not require new metadata fields to be added to CFN.
3. For existing registrations without provenance, use exact logical application names within a
   uniquely matched MAS deployment, checked against its declared endpoints/protocol roles. Existing
   deployment MAS names or the complete logical application set can establish that MAS match.
   Never use fuzzy names, arbitrary prefixes, container position or the first matching record.

Names help associate records inside the trusted deployment scope; they do not authenticate callers.
Physical workload binding is still validated before activation. If zero or multiple candidates
remain, set `Pending` with the conflicting evidence and leave the affected route inactive. An
unregistered or ambiguous application is invalid input, not a reason to create aliases, introduce
a new external dependency or require handwritten adapter configuration. Corrections belong to the
existing application/CFN records. Do not merge or delete legacy duplicate records automatically.

Persist the resolved association before activation. Restarts and scale changes reuse canonical
IDs, while every new physical instance is requalified. Multiple trusted hosts can represent one
logical agent; a wrapper and executor do not become separate agents simply because both run.

For an agent destination, use its stored `agent_id`. For an MCP destination, retain its registered
resource kind internally and use that exact MCP server `id` as the destination reference in the
existing `destination_agent_id` string field. This is an explicit adapter mapping for that legacy
field name, not creation of a shadow agent. Preserve MCP protocol/item-kind metadata in the existing
request/audit representation. The current [CFN handler](https://github.com/cisco-eti/ioc-scale-cfn-svc/blob/d7525b9bf3228b65fd37c1b39d968cce869594d3/pkg/app/grpc_enforcement.go)
checks the reference is nonempty and forwards it unchanged to the CE; no new protobuf field is
required. Qualification must verify interpretation with the deployed CE, rather than infer it
from successful parsing. A resource without a persisted supported destination reference remains
inactive; do not substitute the source agent ID for an external LLM/provider destination.

The same resolved identity envelope reaches `GetDisposition` and the final audit record.
Correlation identifiers remain separate from registered identity. This setup decision does not
wait for the separate CFN audit-ingestion implementation in ADR 0043.

### Generate the complete adapter setup

Both renderers consume one normalized desired generation, including provenance, canonical IDs,
instance bindings, topology, supported coverage, credentials by reference, runtime settings and
qualified versions. They must not resolve identities independently.

This includes the complete equivalent of the current
[`envoy.yaml`](../../demos/docker-compose/noa/config/envoy/envoy.yaml) and its
[`sidecar-spec.yaml`](../../demos/docker-compose/noa/config/envoy/sidecar-spec.yaml), not only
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
        EA --> TA["Registered destinations A"]
    end
    subgraph MB["Docker MAS B"]
        AB["Agents B"] --> EB["Envoy B + Go filter"]
        EB --> TB["Registered destinations B"]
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
    participant P as Deployment platform
    participant R as Reconciler
    participant C as CFN-backed management
    participant A as Adapter applier
    participant V as Installed runtime
    P->>R: Authorized deployment inventory and connection metadata
    R->>C: GET default workspace and existing MAS details
    C-->>R: Persisted MAS, agent and MCP identities
    R->>R: Resolve unique deployment-to-registry association
    alt Missing, ambiguous, unsupported or unauthorized
        R-->>P: Pending with reason, no activation
    else Unique supported association
        R->>R: Persist resolved IDs and deployment provenance locally
    end
    opt All identities, routes and trust bindings resolved
        R->>R: Persist association, render and validate generation
        R->>A: Prepare configuration, credentials and steering
        A->>V: Install safely, hold affected admissions
        V-->>R: Applied generation, source binding and readiness evidence
        R->>R: Recheck authority and generation validity
        R->>A: Activate validated generation
        A-->>P: Active coverage and conditions
    end
    loop Events plus periodic authoritative resynchronization
        P-->>R: Workload, endpoint or credential change
        R->>C: Refresh identity and lifecycle state
        R->>R: Compare desired and applied generations
        R->>A: No-op, safe update, suspend or retire
    end
```

### Continuous reconciliation and safe activation

Perform a complete inventory at startup. Poll management every 5 seconds with up to 20% jitter,
consume Docker events or Kubernetes watches, and perform a full platform resynchronization every
30 seconds. Coalesce bursts for at most 250ms. Bound each management request to 3 seconds and
retry with bounded backoff without extending binding validity. Events are hints, not the sole
source of truth. A missed event, watch restart or controller restart converges through full resync.
No management notification service or CFN changefeed is required.

For each logical binding, reconcile in this order:

1. Observe management, workload, route, credential and installed-runtime state within scope.
2. Resolve identities and produce a deterministic desired snapshot. Record input versions or
   fingerprints and reject partial, conflicting or invalid inventories.
3. Diff against the applied generation. A stable input produces a no-op, not repeated rollouts.
4. Render an immutable candidate and validate route completeness, identity/trust bindings,
   protocol coverage, dependency readiness and release compatibility.
5. Apply owned changes with admissions held where cross-component consistency requires it.
   Use acknowledged reload where qualified; otherwise coordinated drain and rolling restart.
6. Verify the actual configuration and dependencies, recheck that no observed revocation or newer
   generation invalidated the candidate, then activate and record the applied receipt.

This is a coordinated transition, not an assumed transaction across Docker, Kubernetes, CFN and
every adapter. A partial apply cannot be reported as `Active`. Keep an unaffected, still-valid
generation serving when safe, or suspend affected traffic until convergence. Rollback may restore
only a configuration whose identities, routes and credentials remain authorized and fresh; it
must never undo a deletion or revocation. Controller-owned field drift is repaired; unrelated
application fields/resources are not overwritten.

Persist logical associations, input revisions/fingerprints, desired/applied generation, ownership
records, activation receipts and deletion tombstones. Kubernetes extends the existing
`MediationBinding` resources and uses Kubernetes Lease-based leader election. Docker uses one
controller with an exclusive file lock and an fsync/atomic-rename state journal in a named persistent
volume, plus immutable per-generation configuration directories. No additional database is deployed.
Appliers reject writes/activation from an older controller epoch or generation. On restart, inspect
actual runtime state and refresh authority before issuing new activation leases. Never assume the
last write completed. Loss of durable state suspends adoption until it is recovered from backup;
it must not reset deletion history. Keep tombstones for the lifetime of the installation identity.

Runtime settings have explicit field ownership. For automatically managed fields, installation
policy is the desired value for both boot and live reconciliation; an independent process-local
settings write is drift, not a second authority. Applying these values must respect ADR 0043's
validation and per-append snapshot behavior. This does not add global consistency to the existing
Settings API; coordinating multiple runtime instances is new controller work.

### Change and failure behavior

| Observed change | Required reconciliation |
|---|---|
| Endpoint/path/tool set changes | Revalidate affected routes and trust targets; remove obsolete access, then activate a verified generation. Never broaden tool access implicitly. |
| Container/Pod restart, scale or reschedule | Retain logical CFN IDs; refresh physical endpoint/identity bindings and qualify each new instance before use. |
| Agent removal or route revocation | Stop new affected admissions when confirmed, invalidate pending activation/allow receipts, and remove owned bindings safely. |
| MAS deleted in CFN | Suspend all its mediated admissions, persist a tombstone and retire owned adapter resources once safe; do not delete the application or historical audit. |
| Same MAS name created with a new CFN ID | Treat the new management registration as a new lifecycle; resolve and qualify it independently. The old UUID remains tombstoned. |
| Credential rotation or expiry | Stage valid replacements and revalidate bindings; accept overlap only when authorized, revoke old trust and suspend if no valid credential remains. |
| Runtime/image policy changes | Apply only a qualified version combination through the same rollout process; reconciliation is not an automatic upgrade to arbitrary `latest` images. |
| Management/network outage, authorization failure or incomplete listing | Record degraded observation; do not infer deletion or renew authority from a partial result. Bound use of still-valid configuration as below. |
| Apply failure or controller crash | Preserve owned-state evidence, reject partial activation, and recover through reconciliation; runtime validity must not depend on a living controller. |

A confirmed deletion requires an authoritative, correctly scoped management response under valid
access; an empty partial page, timeout or loss of authorization is not a tombstone. Once confirmed,
the still-running workload must **not** cause recreation of the MAS or agent: this controller has
no management write path. A durable tombstone prevents reuse of the deleted identity across
restarts. A new registration in management with a different UUID supplies a new lifecycle intent;
the controller can discover and qualify it automatically using the same binding rules, without a
manual adapter approval. A familiar name alone does not bypass those rules. Kubernetes garbage
collection must not erase the tombstone for the old UUID.

Retirement must not reopen a direct unmediated path. Keep the necessary deny/steering protection
while removing obsolete owned routes, credentials and adapter components. If removing a component
would expose a backend, retain a quiescent guard until a verified alternative protection exists.
An explicitly authorized application de-adoption is a separate operation with a documented loss
of mediation; deletion in CFN alone does not authorize bypass. The application and its data remain
outside automatic adapter garbage collection.

Every active binding has a 30-second validity/freshness lease enforced at the data-plane boundary,
bounded further by credential expiry. Renew only from complete, successful authoritative
verification. A cached last-known-good
generation may operate during a transient management outage only within that lease and while its
credentials remain valid. At expiry, suspend affected admissions under **either** CF decision
failure posture. Invalid/stale identity is not a CF timeout that can use fail-open. A restart cannot
reset the lease age; issue a fresh lease only after verification, and use monotonic elapsed-time
checks within each running instance. The default drain bound is 10 seconds. These are concrete
controller defaults, not a claim of a measured production SLO; installation policy may tighten
them. Polling implies bounded detection delay, not instantaneous revocation. Runtime lease/revocation
enforcement is implemented in the existing adapter boundary and trusted hosts, with no external
lease service. It remains work to implement under this ADR.

Distribute validity through the platform already in use: Docker publishes an atomic control-state
file in a controller-writable, runtime-read-only volume; Kubernetes publishes it on the binding
resource. An in-process reader in the Go filter/verifier and trusted SHADi host watches that exact
binding through the existing Kubernetes API with narrowly scoped read access. Do not rely on
eventual projected-ConfigMap refresh for a 30-second bound. The reader updates a local generation
gate; business requests check that gate without network discovery. Control state carries epoch,
generation, revocation and absolute validity, and rereading an old value cannot renew it. Readers
recover through watch/list resync; loss of updates expires the gate. This introduces no controller
HTTP/gRPC service or independent watcher process.

In-flight work retains the immutable identity/configuration snapshot used for its decision and
audit; never relabel historical records with a replacement agent or MAS ID. Before a held request
causes a new upstream effect, the adapter must also verify that its generation/lease is still valid.
A known revocation prevents a pending allow from being used. Cancel pending work and bound draining;
already-sent remote effects cannot be undone. Preserve their original references and actual outcome
when finalizing records. This ADR does not add guaranteed audit delivery or permit resubmitting
business requests automatically during rollout.

```mermaid
stateDiagram-v2
    [*] --> Discovered
    Discovered --> Pending: Resolve identity, routes and trust
    Pending --> Prepared: Complete validated generation
    Prepared --> Active: Applied and verified, lease valid
    Prepared --> Suspended: Partial apply or authority lost
    Active --> Updating: Desired state changed
    Updating --> Active: New generation verified
    Updating --> Suspended: No valid serving generation
    Active --> Suspended: Revocation or validity expiry
    Suspended --> Pending: Authority restored, no tombstone
    Pending --> Retired: Confirmed deletion
    Prepared --> Retired: Confirmed deletion and safe retirement
    Updating --> Retired: Confirmed deletion and safe retirement
    Active --> Retired: Suspend admissions, safe retirement
    Suspended --> Retired: Confirmed deletion and safe retirement
    Retired --> Discovered: New CFN UUID and independently resolved binding
```

These are the selected per-binding states; they are not yet implemented API enum values. Status must identify the
desired/applied generation, observation freshness, coverage and actionable failure reason. Aggregate
MAS health must expose partial coverage rather than hiding failed bindings behind healthy ones.
No business payloads or credential material belong in reconciliation events or status.

## Alternatives considered

| Alternative | Reason for not selecting it |
|---|---|
| Copy IDs or extend the NOA scripts | Retains demo topology and manual drift; does not handle arbitrary MAS or lifecycle changes. |
| Resolve only `MAS_ID` at boot | Leaves agent IDs, routes, credentials and steering inconsistent, and never reconciles later changes. |
| Separate discovery logic in each adapter | Duplicates association rules and can give Envoy and SHADi different identities for the same agent. |
| Use Observe/OXP traces or SDK session topology | Couples setup to instrumentation and traffic history; these are not authoritative registry or workload identities. |
| Watch the CFN database directly | Couples deployment to storage internals and bypasses management authorization/lifecycle semantics. |
| Automatically trust names, ports or all discovered connections | Cannot establish identity, required routing semantics or permitted adoption scope. |
| Events without periodic full reconciliation | Missed events and controller downtime can leave stale configuration indefinitely. |

## Consequences and implementation scope

The same logical agent keeps its persisted CFN identity across adapters and runtime replacement.
Both adapters receive a complete generated configuration and an explicit update/removal lifecycle.
The cost is a durable control plane, trusted discovery rules, automated credential/admission
integration and runtime support for safe activation, revocation and freshness enforcement.
Missing facts become visible onboarding failures rather than guessed configuration.

The implementation is owned here: extend `ioc-operator`, add the shared resolver/state loop,
implement the two platform clients and two adapter renderers/appliers, generate credential/binding
configuration, and enforce generation validity in the existing data-plane components. Initial
application uses coordinated restart; add hot reload only where already supported and qualified.
Applied receipts contain installation epoch, generation hash and instance identity; activation
requires matching receipts from the affected route's host/filter/verifier and steering checks.

There is no external design decision or new CFN API left as a prerequisite. Access to the existing
CFN registry, the deployment platform and its trust credentials is an installation input. Missing
registrations, ambiguous topology, incompatible protocols or invalid credentials have the defined
`Pending`/`Suspended` result; automatic discovery does not manufacture missing truth. This is a
complete solution for supported, registered deployments, not a claim to infer arbitrary opaque
applications. Production audit still targets CFN without the local Explorer/database; actual CFN
ingestion and delivery remain separate work in ADR 0043 and do not block adapter setup.

## Acceptance evidence

Qualify both adapters on Docker/Compose and Kubernetes/Minikube within their stated coverage:

1. Deploy NOA and an unrelated MAS with existing application deployment metadata and reusable
   platform policy, with no copied IDs or handwritten adapter routes. Inspect the actual generated
   setup, traffic steering, CFN disposition envelope and final record identity for each route.
2. Reuse existing registered MAS/agent/MCP IDs without duplicate aliases or management writes.
   Test missing records, ambiguous matches, typed endpoints and two deployments using equal display
   names. Verify MCP reference interpretation through the deployed CE and record path. Unsupported
   inputs stay inactive with reasons.
3. Change endpoints, paths, tools and runtime settings; restart/scale workloads and rotate credentials.
   Verify convergence, preserved logical IDs, exact physical bindings and no-op reconciliation.
4. Delete an agent, route and MAS in management. Verify bounded admission shutdown, owned-resource
   cleanup without bypass, preserved history and tombstones that survive restart. Recreate a name
   with a new ID and verify independent automatic binding and qualification before activation.
5. Lose management access, omit an event and return partial inventories. Verify that outages do not
   become deletions, full resync repairs drift, and expired leases stop mediation even if the
   controller is down. Measure the configured detection and staleness bounds.
6. Interrupt each rollout stage, run competing reconcilers and crash/restart components. Verify
   fencing, recovery, no partial activation, and no rollback to revoked identities or credentials.
7. Hold concurrent requests across an update/revocation. Verify that pending revoked work cannot
   forward, records keep original IDs, and independent execution counts corroborate allow/block
   outcomes. Report coverage and audit delivery limits separately from controller readiness.

Documentation checks validate this ADR and its links only. Passing them does not constitute any
of the runtime evidence above.
