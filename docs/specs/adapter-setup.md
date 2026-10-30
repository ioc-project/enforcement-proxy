# Automatic adapter setup and deployment identities

<!-- kind: source -->

Status: accepted target, updated 2026-10-30 under
[ADR 0044](../decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md).
Implementation is tracked separately under `lqyw` and is not yet delivered. The existing Helm chart, demo setup scripts and scoped
Istio operator do not yet implement this complete contract. Examples below define the target
input; they are not currently accepted CLI, Helm or CRD syntax.

## Ownership and boundary

The deployment owner supplies existing canonical MAS, agent and MCP server IDs once. A shared
controller propagates them to workloads and generates the complete Envoy + sidecar or SHADi setup.
Endpoints, routes and runtime integration come from platform discovery, existing application
connection settings and reusable installation policy. The controller watches these inputs for updates.

There are no CFN registry reads, membership checks, management writes or name/URL joins. No
`GetMASIdentity` method, discovery token or new CFN contract is required. The existing
[GetDisposition contract](enforcement-contract.md) still governs per-call enforcement. Audit
destinations and CFN ingestion remain governed by [audit persistence](audit-persistence-settings.md).

One `ioc-operator --platform=kubernetes|docker` controller manages its authorized installation
scope. It does not require another backend service, broker, database or OXP/SDK discovery source.
Platform permissions, trust material, compatible adapter images and CF access for enforcement
remain installation inputs. Automatic setup does not infer arbitrary opaque application behavior
or add protocol coverage beyond the installed, qualified integrations.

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
```

| Field | Required meaning and validation |
|---|---|
| `workspace` | Fixed `default`; omission normalizes to that value. Reject another value. No workspace UUID lookup or user-selected workspace. |
| `mas_id` | Required, nonempty canonical MAS ID supplied by the owner. Preserve exactly; do not derive it from the deployment name. |
| `workloads[].workload_ref` | Exact local object reference within adopted scope. Compose uses project/service; Kubernetes uses namespace/owner kind/owner name in the selected cluster. No fuzzy or first-match selection. |
| `workloads[].kind` | `agent` or `mcp_server`, independent of ID shape. |
| `workloads[].agent_id` | Required for `agent`; mutually exclusive with `mcp_server_id`. |
| `workloads[].mcp_server_id` | Required for `mcp_server`; mutually exclusive with `agent_id`. |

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

## Propagation and generated configuration

Build one immutable desired generation from the identity revision, discovered topology, compatible
integration and installation policy. All consumers receive that generation; adapters cannot perform
independent identity resolution or generate fallback aliases.

| Consumer | Generated identity/configuration |
|---|---|
| Adopted workload template or trusted wrapper | Protected logical identity metadata and supported `MAS_ID`, `AGENT_ID` or `MCP_SERVER_ID` settings; `WORKSPACE=default` where consumed. |
| Envoy + Go sidecar filter | Complete listeners, clusters/endpoints, matches/rewrites, TLS, filter composition, mounts and `SidecarSpec` with MAS/source/destination IDs and physical caller bindings. |
| SHADi trusted hosts | Host roles, executor/IPC integration, peer and transport settings, credentials, supported routes, preconnect and verifier address. |
| SHADi Go verifier | Trusted certificate-to-MAS/member registry, source/destination routes, protocol/tool constraints, credentials and shared runtime settings. |
| Shared mediation and audit | Exact configured logical identity envelope, separate from activity, session, transport and correlation references. |

Application code need not consume these environment variables; supported wrappers/adapters consume
the generated configuration. Injecting environment values into existing processes requires container
recreation or a Pod rollout. The applier must coordinate that replacement with adapter configuration
and traffic steering, including when the MAS was onboarded and running before proxy adoption.

The verifier obtains `mas_id` from its trusted registry after authenticating the caller. An app's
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

## Placement and activation

Docker uses one Envoy gateway per MAS; Kubernetes/Minikube uses an injected Istio Envoy per adopted
workload Pod. SHADi uses one verifier deployment per MAS and trusted hosts for its supported
workloads. One installation controller manages them all, preserving per-MAS isolation. A shared
workload spanning unrelated MAS cannot be adopted without a supported distinguishing identity boundary.

The controller stages immutable workload settings, adapter configuration and credentials, verifies
matching applied-generation receipts and actual steering, then activates. No partial generation
is `Active`. Hot reload is allowed only where qualified; coordinated drain/restart is the initial
general mechanism. Unsupported application integrations stay `Pending` with an actionable reason.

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

Kubernetes persists bindings/control state in `MediationBinding` and fences leaders with Leases.
Docker uses an exclusive controller lock, atomic durable state and immutable generation directories
on a persistent volume. Applied receipts include installation epoch, generation and physical
instance identity. Runtime readers consume platform binding watches or an atomic read-only control
file and enforce a local generation gate; no new controller network service is introduced. Eventual
ConfigMap volume projection alone is insufficient for the validity bound.

Retirement records fence bindings/generations, not CFN UUIDs forever. Only an explicit new desired
revision can create a replacement binding, subject to full qualification. Cached old configuration
or receipts cannot resurrect retired state. Loss of durable state suspends adoption until recovery.

Historical/in-flight audit records keep the decision-time IDs. Recheck the gate before a held
request creates an upstream effect, reject pending retired allows and retain actual outcomes for
already-forwarded work. Automatic setup does not change audit delivery guarantees.

## Status and acceptance

Expose `Pending`, `Prepared`, `Active`, `Updating`, `Suspended` and `Retired` binding states with
configuration revision, desired/applied generation, platform observation freshness and coverage.
These are target semantics, not implemented API enum values. Distinguish missing IDs, conflicting
assignment, absent workload, unsupported route/integration, stale observation and failed apply.
Partial MAS coverage must remain visible; no payloads or credential secrets belong in diagnostics.

The [ADR acceptance evidence](../decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md#acceptance-evidence)
is required for both adapters on Docker and Kubernetes. It includes two unrelated MAS, exact ID
propagation, existing-MAS adoption, zero CFN discovery calls, endpoint/scale changes, explicit ID
replacement/removal, partial apply/crash recovery, lease expiry, no-bypass retirement and immutable
audit identity. Test the lack of CFN-only deletion detection explicitly. Documentation checks alone
do not qualify runtime behavior.
