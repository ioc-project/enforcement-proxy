# Dependencies

<!-- kind: source+generated · source of truth: this file for project edges; Beads for task edges -->

This file owns project-level relationships. Beads owns issue dependencies, status, assignees and
dates. An external library dependency is distinct from needing an upstream feature or agreement.

## Repository ownership

[Cognition Fabric](https://github.com/ioc-project/cognition-fabric) groups the CF APIs,
CFN runtime, management API/UI, CE samples and shared deployment assets under `deploy/`.
The observability project formerly called OXP is now [SCOPE](https://github.com/ioc-project/scope).
Historical module paths and contract links identify
their exact revisions; a repository move alone does not change the consumed wire contract.
The proxy adopts the `ioc-project` API and CFN modules from the same pinned revision
of [CF PR #135](https://github.com/ioc-project/cognition-fabric/pull/135). The
[module adoption specification](specs/enforcement-contract.md#repository-transfer-and-go-module-adoption)
records its merged main commit and verified public module retrieval. Live migrated-stack
qualification remains pending.

The [setup CLI](../cli/README.md) bundles deployment resources for optional CF/SCOPE
provisioning. Its installed image-based flows require native MAS inputs, tools and image
access, but no external source checkout. CF source workflows use that monorepo's
root environment and bundled deployment assets, without a separate Deployment checkout.

### Cognition Fabric images

CF PR #135 publishes CFN, Management, UI, Demo CE and Template CE images under
`ghcr.io/ioc-project`, preserving their `ioc-scale-*` package names. The proxy's
bundled CLI platform and Minikube defaults use that registry; Docker demo owner
samples select it through `CF_REGISTRY`. Existing installations retain explicit
registry/tag overrides, including values from an external CF environment file.

The [merged-main publication](https://github.com/ioc-project/cognition-fabric/actions/runs/45412071226)
succeeded on 2026-11-24. That release published all five images with `latest` and
`2026-11-24-a5d8370`; Management and UI also received `main`. The database uses
`ioc-scale-db:0.2.0`. Mutable tags can advance with later upstream publications.
Use the dated tag through `CFN_SVC_TAG`, `CF_MGMT_SVC_TAG`, `CF_UI_TAG` and
`CF_DEMO_CE_TAG` when pinning this release. As verified on 2026-11-27, all five CF
image packages and the database package are public; an anonymous CFN image pull
also succeeded. These CF packages no longer require registry authentication.
This does not change access to the proxy's own packages; see the
[proxy image catalogue](../deployments/images.md#published-repository-migration).
Live migrated-stack qualification remains a separate prerequisite.

### SCOPE Cognition Fabric integration

The managed stacks follow [CF #139](https://github.com/ioc-project/cognition-fabric/pull/139),
merged on 2026-11-26 at `6b67a1bc904d9b80b5322d3d516098b458dc67ad`.
Its merged tree matches the reviewed revision
`90383c4add84dc22c44009cbdaf1e43db78efacd`. The proxy adopted this topology in
[PR #404](https://github.com/ioc-project/enforcement-proxy/pull/404), also merged
on 2026-11-26; its [images and Helm chart were published](../deployments/images.md#published-repository-migration).
The API is
`ioc-analytics-api`, initialization uses `scope-clickhouse-init` and
`scope-rabbitmq-init`, and `norm` is the only background worker. The previous
embedding, MCE, grouping, hierarchical grouping, analysis, decision-block and
stateful-eval deployments are retired. CF Go modules and protobuf contracts are
unchanged by this deployment update.

The default registry is `ghcr.io/ioc-project/container-images`. The images are
`scope-cognition-fabric-ioc-analytics-api`, `scope-cognition-fabric-event-exporter`
and `scope-norm-worker`. Released API/exporter tag `0.1` and norm tag `1.2.0`
were available on 2026-11-26. All three packages were verified public on 2026-11-27,
with an anonymous API image pull also successful. Defaults follow upstream `latest`; pin a release or
digest for reproducible installations:

```dotenv
SCOPE_REGISTRY=ghcr.io/ioc-project/container-images
SCOPE_API_IMG_TAG=0.1
SCOPE_EVENT_EXPORTER_IMG_TAG=0.1
SCOPE_IMG_TAG=1.2.0
# Optional complete image references override registry/tag selection:
# SCOPE_API_IMAGE=ghcr.io/ioc-project/container-images/scope-cognition-fabric-ioc-analytics-api@sha256:...
# SCOPE_EVENT_EXPORTER_IMAGE=ghcr.io/ioc-project/container-images/scope-cognition-fabric-event-exporter@sha256:...
```

`SCOPE_API_IMAGE` takes precedence over the compatibility aliases
`SCOPE_ANALYTICS_API_IMAGE` and `OXP_API_IMAGE`. Explicit per-service Minikube
image overrides remain authoritative. Helm's existing `images.oxp` key and the
CLI's public `platform.oxp_url` remain compatibility interfaces; both address the
SCOPE API. `platform.analysisWorkers` and the demo `*_K8S_ANALYSIS_WORKERS`
switches now control normalization only. Retired worker tuning is ignored.

The CF integration image enables the Cognition Store and realtime endpoints;
the manifests explicitly set `SCOPE_ENABLE_COGNITION_FABRIC_ENDPOINTS=true` and
`SCOPE_API_RELOAD=false`. Generic SCOPE API images are not substitutes. The API
still listens on 8000, uses PostgreSQL's internal port 5432 and ClickHouse's
`default` database, and disables caching. Demo CE reads `SCOPE_API_URL` since
[CF #179](https://github.com/ioc-project/cognition-fabric/pull/179). Its managed-network
default is `http://ioc-analytics-api:8000`. The Docker and Minikube qualification fixtures and
the v1 CLI Demo CE recipe also pass the same value as `OXP_API_URL` because the supported
`2026-11-24-a5d8370` image reads only that name. Use `SCOPE_API_URL` for overrides.
An explicitly empty `SCOPE_API_URL` disables SCOPE access for the CE, even if
`OXP_API_URL` is set. The legacy URL is used only when the canonical name is absent.
The managed SCOPE API waits for PostgreSQL initialization. Helm initialization and
readiness checks connect to the maintenance database `postgres`, including on
existing volumes. Set `SCOPE_POSTGRES_DB` to select a separately provisioned
Cognition Store database. Management continues to use `cfn_mgmt`.
Redis is no longer deployed by the managed recipes. Existing CLI Helm releases
mark their Redis PVC for retention on upgrade. Before upgrading an existing CLI Helm
installation, check the Management Deployment's `POSTGRES_DB`. Earlier CLI versions
could apply `SCOPE_POSTGRES_DB` to Management too. If Management used that database,
back up and migrate its data to `cfn_mgmt` before changing the connection.
Docker uses `SCOPE_WORKER_PLATFORM` (default amd64) and `SCOPE_INFRA_PLATFORM`;
`SCOPE_ANALYTICS_API_PLATFORM` and `DEMO_EVENT_EXPORTER_PLATFORM` can override
individual demo images. Native charts retain their existing architecture policy.

The standalone [v2 Compose examples](../demos/README.md) start a Template CE
with a static allow or deny decision. The CLI configures its
`COGNITION_STORE_URL` on the private platform network. The CLI generates
`.ioc-proxy-cli/<name>/platform.env` on first use. Keep it with the volumes.

All managed stacks include the exporter on OTLP port 4417. Qualification
fixtures deliver matching events to the Demo CE. The CLI defaults to
`rules: []`, making callbacks opt-in. For v1 CLI Compose, supply
an absolute `EVENT_EXPORTER_CONFIG_FILE` path (relative paths resolve inside the
materialized platform directory); for the standalone Helm chart, override
`platform.configs.event-rules.yaml`. OTLP logs fan out to ClickHouse and the
exporter. Neither the proxy nor the CLI imports a SCOPE Python client.

#### Existing deployment migration

The standalone Compose demos use the CLI's bundled platform assets. Only
qualification workflows that overlay a CF checkout need a revision containing
merged PR #139. Before upgrading an existing Compose project, stop/remove **only** its retired `oxp-api`, `oxp-clickhouse-init`,
`oxp-rabbitmq-init` and seven retired worker containers using their exact
`com.docker.compose.project` and `com.docker.compose.service` labels. Do not use
blanket orphan removal on shared qualification projects. Stop the
old API first so its host port does not conflict with the replacement. The demo
launcher intentionally does not silently remove workloads from the shared CF stack.

When upgrading a CLI-managed Compose platform, `docker compose up -d` can leave
the retired `redis` container running. Use the platform's original Compose project
name to find it:

```sh
docker ps -a --filter 'label=com.docker.compose.project=<original-project-name>' \
  --filter 'label=com.docker.compose.service=redis'
```

Once you confirm the container belongs to the old CLI platform and no workload
still uses it, stop and remove only that container by ID.

Keep the project/network `ioc-scale-cf-deployment`, existing `oxp_*` volume keys,
PVC names and original credentials. Kubernetes Helm upgrades remove retired
release-owned resources; the API uses a new Deployment name because its selector
changes. Storage workload names remain stable. RabbitMQ exchange `claris` and
queue `new_session_in` are unchanged. Existing NOA application images keep their
published names; this migration only changes the SCOPE infrastructure.

Rendering, unit tests and CI establish configuration compatibility, not a live
CF/CE qualification. Sessions, callback delivery and persistent-data reuse still
require an opt-in run against the selected upstream releases.

## Security updates and transport compatibility

The 2026-11-25 dependency review covers 14 Dependabot alerts across seven advisories.
FastMCP is pinned to 4.1.2 in both Example MAS applications. The Go OpenTelemetry
family is pinned to 1.47.0; its minimum Go 1.26 requirement also updates the build,
CI and demo toolchain to the official 1.26.11 release. These changes address six
alerts after the manifests reach the default branch and GitHub rescans them.

| Advisory | Manifests / alerts | Treatment and applicability |
|---|---|---|
| [GHSA-7xgj-8392-5q4r](https://github.com/advisories/GHSA-7xgj-8392-5q4r) | Both Example MAS requirements; #421, #423 | FastMCP 4.1.2 fixes authorization after transforms |
| [GHSA-vqqp-x5qm-5qp4](https://github.com/advisories/GHSA-vqqp-x5qm-5qp4) | Both Example MAS requirements; #420, #422 | FastMCP 4.1.2 fixes OAuth issuer binding |
| [GHSA-q7gw-24fr-5p69](https://github.com/advisories/GHSA-q7gw-24fr-5p69) | `backend/go.mod`; #418, #419 | OpenTelemetry SDK/trace 1.47.0 fixes U+FFFD attribute-limit bypass |
The same dated review also investigated rustls alerts in the now-removed SHADi and
native MCP/SLIM workspaces. Their MLS dependency prevented a compatible rustls upgrade;
that finding was not a claim that the alerts were harmless. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md)
removes those workspaces and transport dependencies rather than retaining or upgrading them.
The [pre-retirement dependency review](https://github.com/ioc-project/enforcement-proxy/blob/caec868f/docs/dependencies.md#security-updates-and-transport-compatibility)
preserves the exact constraints, advisory analysis and reproduction commands as history.
The independent Envoy Wasm workspace remains. Removal is not a claim that GitHub has
rescanned the default branch or closed any alert.

## Relationship taxonomy

`depends on` names a required provider; `blocks` is used only for an actual prerequisite;
`relates to` carries context without blocking; `part of` is organizational membership;
`supersedes`, `duplicates` and `contradicts` describe record relationships.

## Dependency graph

```mermaid
flowchart LR
    CF[CF: contract and decision service] --> EP[Enforcement Proxy]
    L9[L9: semantic schemas] --> EP
    EP --> CE[Enforcing-tier consumers]
    OPENSHELL[NVIDIA OpenShell: supervisor middleware] --> EP
    LAB[MAS-Lab: KPI validation venue] -.-> EP
```

Arrows point from provider to dependent. CF is the only fabric counterparty. Adapters use CFN-owned audit append directly; the proxy has no internal audit service. No direct SCOPE/store reads.

## Project-level dependencies

| ID | Relationship | Our owner | Current dependency / evidence |
|---|---|---|---|
| P1 | L9 schemas → proxy | Jean | Reference-only CF submit limits body-schema coupling; unknown L9 fields are not copied into `extra`. New metadata requires registry review. A real schema-change qualification remains `ses`; generic HTTP mediation does not prove semantic compatibility |
| P2 | CF tracing → proxy | Jean/Rafael | Deferred with no date; historical PR #294 closed without merge (verified 2026-10-28); future adoption or continued-hold communication remains `-rn7` |
| P3 | CF enforcement → proxy | Jean/Rafael | GetDisposition and CFN audit are published/consumed by Envoy and OpenShell. Named local native campaigns establish scoped delivery/readback evidence; `hck.2` retains release-profile OpenShell audit qualification, with production CFN/CE compatibility and transport/packaging under `hck.1` and `vpf.2`. Configurable timeout/NOA measurements were accepted (`2my.6` closed). The proxy has no UI/DB/BFF or local debug persistence (ADR 0047) |
| P4 | Proxy → production CE enforcement | Jean | Production CE integration is a December target; Demo CE exercises configured identity/content rules without production semantic qualification |
| P5 | Proxy → Detective Investigations enforcement | Jean | Target consumer; no new integration proof recorded |
| P6 | Security Detections ↔ proxy | Rafael | Analytics relationship; not gated on mediation |
| P7 | MAS-Lab ↔ proxy | Jean | KPI venue under ADR 0040; engagement and hosting capacity reported by the owner on 2026-10-08, no run there yet; Mycelium has no December role |
| P8 | Proxy → IoC | Jean | Enforcement component of the IoC Cognition Fabric, ADR 0005 |
| P12 | NVIDIA OpenShell → OpenShell flavor and AgentBridge | Corentin (Jean: architecture sponsor) | December runtime and AgentBridge host under ADR 0045 through RFC 0009 supervisor middleware. Research-preview, HTTP/1.x-only contract pinned to official v0.1.6 (`ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47`); Go adapter, Docker planner and native Kubernetes operator are on main with scoped local CF/OXP evidence. The [contract](specs/openshell-middleware.md) records TLS/JWT authentication, fail-closed behavior and limits. No upstream engagement or production/release qualification recorded |

Corentin owns technical follow-through with the OpenShell maintainers for P12.
P9-P11 are retired transport/hosted-mode dependencies under ADR 0051; their historical
IDs and rationale remain in the pinned source and ADRs.
Jean retains architecture/security review and escalation; Rafael owns API and audit interfaces.
See [team collaboration boundaries](team-assignments.md#agentbridge-collaboration-with-the-core-team).
This assigns responsibility without asserting upstream contact or support has been confirmed.

<a id="experimental-native-mcp-dependency"></a>

## Retired native MCP dependency

The SHADi sender host, native MCP transport fork and SLIM dependencies are removed,
not postponed install options. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md)
links the pre-retirement contracts. Historical upstream investigations, fork risks and
local campaigns do not establish current support or a continuing upstream merge dependency.
MCP over configured HTTP remains supported by Envoy and OpenShell.

## Retired dependencies

The original full OXP tracing path was replaced by the deferred CF tracing target (ADR 0009).
Envoy uses external activity references. CF and CEs own Cognition Store reads. The proxy-owned eBPF tracing loader
is retired (0018); the scoped NOA MCP ingress guard is a separate packet-isolation feature.
Native Rust data-plane hosting was superseded by Go (0030). Historical ADRs retain those decisions.

## Roadmap and Feature Dependencies

Use `bd ready`, `bd blocked` and `bd show <id>` after the
[guarded main synchronization](README.md#beads-synchronization). Publish intentional task changes
through guarded export; the committed main snapshot is authoritative. [Roadmap](roadmap.md) and [actions](actions.md)
are generated from that export. Shared Go code means each future adapter need not duplicate CF
contract logic. Do not describe schema evolution as six independent rewrites.

## Open Questions

[ADR 0033](decisions/0033-content-availability-and-item-identity-before-enforcement.md)'s CF content/item
alternatives are superseded by ADR 0036 (recorded 2026-10-29). Remaining topics include KPI targets (`j5d`),
identity trust, protocol coverage and metadata validation. Future modify/inject fields do not block basic adapter integration. The Enforcement
GetInfo proposal was withdrawn as unnecessary on 2026-10-28 (`4t7`). Full tracing stays deferred; input needed for an actual policy
decision cannot simply be assumed to arrive from that deferred workstream.
