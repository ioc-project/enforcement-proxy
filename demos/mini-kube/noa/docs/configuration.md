# NOA Minikube configuration

[Back to the run guide](../README.md)

## Environment precedence

Both infrastructures use the CF deployment environment followed by the NOA demo
environment. Kubernetes additionally accepts an optional override file. The order is:

1. `${DEMO_CFN_DEPLOYMENT_ROOT:-../ioc-scale-cf-deployment}/.env`.
2. `${DEMO_ENV_FILE:-demos/docker-compose/noa/.env}`.
3. `${NOA_K8S_LLM_ENV:-demos/mini-kube/noa/config/.env}` (optional).
4. Exported shell values.

Files are parsed as data; shell expressions are never executed. No copied credentials
are required if the existing CF/demo settings already provide LLM access. The
[optional template](../config/.env.sample) lists Kubernetes overrides.

### LLM access

Set `AI_GATEWAY_BASE_URL`, `AI_GATEWAY_API_KEY` and optionally `NOA_LLM_MODEL`
(default `azure/gpt-4o`). The same settings feed the native applications; worker
provider settings are stored separately in `demo-worker-env`. Database, JWT,
RabbitMQ and local UI secrets are generated for this isolated stack. Repeated
startup preserves database passwords and updates the selected LLM settings.

Secret values are not included in Helm values or `action=config`/`action=images`.

## Values from environment variables

`helm/values.yaml` uses the same `${VAR:-default}` syntax as
`ioc-scale-cf-deployment/docker-compose.yml`, for example:

```yaml
repository: "${CF_REGISTRY:-ghcr.io/cisco-eti}/ioc-scale-cfn-svc"
tag: "${CFN_SVC_TAG:-latest}"
# Explicit public workload settings:
environment:
  CE_CONTEXT_WAIT: "1s"
```

The launcher resolves these expressions from the same CF/demo `.env` files and
shell precedence before passing values to Helm. No env file is executed.

```sh
CFN_SVC_TAG=latest CF_DEMO_CE_TAG=latest CE_CONTEXT_WAIT=1s \
  make demo name=noa adapter=envoy infra=mini-kube action=config
```

Helm itself does not load the host environment. Direct `helm template` uses the
expression defaults; standard explicit overrides remain available, for example
`--set-string images.demo-ce.tag=latest`. Use the launcher to load `.env` and
assemble the full adapter/platform configuration.

Sensitive variables such as API keys, passwords and tokens are excluded from
public interpolation. Containers retain their Kubernetes Secret references,
including Collector's own `${env:...}` expressions resolved inside its pod.

## Image selectors

Enforcement images use the same `scripts/lib/enforcement-images.sh` resolver as
Compose and the standalone Minikube deployment. Select `images=local` (default)
or `images=pull`, or persist `DEMO_IMAGES` in the demo environment. See the
[shared image selectors](../../../../deployments/images.md) for full references
and tag settings. The operator additionally supports `OPERATOR_IMAGE` and
`ENFORCEMENT_OPERATOR_TAG`. CF's published tag pins do not rename local builds;
shell, demo and optional Minikube override tags do. Image rendering performs no
pulls, builds or cluster operations. Pull failures stop startup without fallback.
Only the selected adapter's enforcement images are prepared; switching an existing
Envoy installation to SHADi additionally prepares the operator for cleanup.

Both adapters prepare the MCP ingress guard through this same resolver:
`ENFORCEMENT_MCP_GUARD_TAG` selects its tag and `MCP_GUARD_IMAGE` selects a complete
reference/digest. The published repository is
`ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-mcp-ingress-guard`; the local
repository is `ioc-mcp-ingress-guard:dev`. `images=pull` always pulls the selected
guard, including with `build=false`, and never replaces it with a local build.
`NOA_K8S_IMAGE_MCP_GUARD` remains the final Kubernetes-specific override.

Both launchers read [shared defaults](../../../docker-compose/noa/config/defaults.json)
for the published MAS, demo-ce and event exporter. Select an explicit tag or latest:

```sh
CF_DEMO_CE_TAG=latest DEMO_MAS_IMAGE=ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest \
  make demo name=noa adapter=envoy infra=mini-kube action=images
```

The same selectors can be placed in the shared demo env file. Kubernetes honors
`CF_REGISTRY`, `IOC_SCALE_DB_TAG`, `CF_MGMT_SVC_TAG`, `CFN_SVC_TAG`, `CF_UI_TAG`,
`OXP_API_IMAGE`, `OXP_REGISTRY`, `OXP_API_IMG_TAG`, `OXP_IMG_TAG`,
`NOA_EVENT_EXPORTER_TAG`, `DEMO_EVENT_EXPORTER_IMAGE` and `CF_DEMO_CE_TAG`.
As in CF's NOA overlay, `OXP_REGISTRY` also selects the event-exporter repository
and `NOA_EVENT_EXPORTER_TAG` selects its tag. `DEMO_EVENT_EXPORTER_IMAGE` overrides
that complete reference; `DEMO_EVENT_EXPORTER_TAG` remains an optional tag alias.
A specific
`NOA_K8S_IMAGE_<KEY>` wins over these selectors: uppercase the key and replace
hyphens with underscores, for example `NOA_K8S_IMAGE_SHADI_HOST`.

`images.<key>` accepts a full image reference/digest or `{repository, tag}`;
empty tags resolve to `latest`. Local artifacts are loaded into a namespace-scoped
registry by immutable digest, including the demo operator. The optional operator
inside the proxy chart defaults to `latest`/`Always`; the demo overrides that image
for its separate operator-only release.

## Runtime settings

### Isolated qualification profile and journal mTLS

Set `NOA_K8S_PROFILE=ioc-noa-<session>` and a private `KUBECONFIG` to run a
separate qualification cluster. The launcher accepts only that explicitly
selected profile (or its historical `ioc-istio-qualification` default); it
never selects the active kubectl context. Do not reuse another session's
profile or kubeconfig. Set distinct forwarded ports when sessions coexist.

For the Envoy demo, `NOA_K8S_JOURNAL_TLS=true` selects existing journal Secrets:

| Secret | Certificate identity / purpose |
|---|---|
| `noa-journal-server` | Server-auth certificate with DNS SAN `journal.noa.local` |
| `noa-journal-envoy` | Client-auth URI SAN `spiffe://noa.local/journal/envoy` |
| `noa-journal-noa-schedule-agent` | Client-auth URI SAN `spiffe://noa.local/journal/noa-schedule-agent` |
| `noa-journal-noa-itinerary-agent` | Client-auth URI SAN `spiffe://noa.local/journal/noa-itinerary-agent` |
| `noa-journal-noa-concierge-agent` | Client-auth URI SAN `spiffe://noa.local/journal/noa-concierge-agent` |
| `noa-journal-noa` (protected profile only) | Client-auth URI SAN `spiffe://noa.local/journal/noa` |

Provision these in the demo namespace, each containing only `ca.crt`, `tls.crt`
and `tls.key`. Issuance belongs to the deployment's PKI. Neither the chart nor
operator creates signing keys or certificate values. Keep signing keys outside
Pods, release values, annotations and evidence exports. The server enforces the
listed writer allowlist; each writer mounts only its own Secret read-only.
The server Secret uses group-readable projection for the non-root process.
The gateway uses a full directory mount, without `subPath`.

The operator watches workload Secret resource versions and rolls the affected
Pod configuration. TLS credentials are loaded at process/configuration startup;
projecting new Secret bytes alone does not reload existing TLS connections.
Restart the journal after server/trust changes and roll the gateway after its
client changes. Coordinate trust overlap, drain and retry observation during
rotation. Queues are bounded in-memory best effort: neither rollout nor restart
promises crash durability or zero loss. This option secures the journal only;
CF plaintext and the historical demo peer-binding exceptions remain separate.
Enable `NOA_K8S_PROTECTED_LOCAL=true` as well to select the protected moderator's
`istio_local_workload` routes and strict specialist mesh identities. That profile
also provisions dedicated ServiceAccounts, pinned Istio CNI, Calico isolation and
exact upstream TLS SANs. It adds the moderator writer in the table above. See
[protected activation and qualification](../README.md#protected-local-moderator-identity).

For protected Pods, run `revoke-local` before changing referenced client Secret
bytes: it stops the moderator and removes old grants before the update. After
`adopt` or `configure`, inspect the replacement's protections, run `approve-local`
and verify the new Pod UID/IP/hash and acknowledged delivery. The operator
refuses to carry a populated old grant across the credential hash change.
Server-leaf rotation still requires a journal restart; same-CA leaf rotation
does not establish old-leaf revocation or CA rollover.

`NOA_K8S_JOURNAL_TLS=false` retains the historical local plaintext journal.
The secure option currently rejects SHADi rather than silently ignoring it.

### Shared runtime values

The Compose settings `CF_ENFORCEMENT_TIMEOUT`, `AUDIT_JOURNAL_QUEUE_CAPACITY`,
`AUDIT_JOURNAL_RPC_TIMEOUT`, `MAX_MEDIATED_BODY_BYTES`, `AUDIT_CAPTURE_MAX_BYTES`
and `AUDIT_REDACT_PATTERNS` also configure Kubernetes. SHADi's application decision
budget uses that same CF timeout. Local CF/journal service DNS is selected for
this cluster; plaintext development transport is explicit and fail-closed.

The CE receives `CE_CONTEXT_WAIT` (default `1s`) and optional
`CE_CONTEXT_ATTEMPTS`/`CE_CONTEXT_RETRY_WAIT`. The selected adapter uses the same
CE evidence behavior as Compose. `DEMO_CONTENT_CONFIG` selects a policy file;
the default is the shared NOA policy. No duplicate policy is maintained at runtime.

`LOG_FORMAT` (`console` or `json`), `LOG_LEVEL` and `NO_COLOR` configure both
proxy adapters, including operator-injected proxies. `DEMO_CE_LOG_FORMAT` selects
the Demo CE format independently; it shares `LOG_LEVEL` and `NO_COLOR` with the
proxy, matching Compose. These console logs do not replace persisted audit evidence.

Both infrastructures forward `AUDIT_PERSISTENCE_MODE` to mediation-core, defaulting
to `AUDIT_PERSISTENCE_MODE_INTERNAL` when absent or empty. The shared NOA `.env`,
optional Kubernetes overrides and shell use the precedence above. The four symbolic
modes are `INTERNAL`, `NONE`, `CFN` and `INTERNAL_AND_CFN`, each with the
`AUDIT_PERSISTENCE_MODE_` prefix. CFN delivery remains pending. Settings GET/PATCH
changes the process's active mode until restart, which restores the selected boot
mode. The standalone proxy chart uses `mediationCore.auditPersistenceMode`;
the NOA demo uses its own chart and the environment setting instead.

## Istio transport correlation

Operator-managed A2A proxies use preserve-mode Wasm and a native active-span bridge
before the Go filter. With no original HTTP carrier, Go uses the HCM's existing
trace/span IDs for transport correlation and removes the internal bridge headers.
It leaves `traceparent` absent for the router to inject the tracer's complete carrier,
including its sampling flags. Original `traceparent`/`tracestate` and native Observe
carriers retain their existing ownership. Malformed HTTP carriers are not repaired.
The bridge does not change the tracing provider or sampling settings, and creates
no application activity evidence.

This requires the matching operator, Go plugin and Wasm artifacts in the qualified
bundle. The [operator configuration](../../../../deployments/helm/ioc-enforcement-proxy/operator.md#istio-transport-correlation)
describes validation and boundary parent linkage. Standalone legacy bootstrap fallback
is unchanged. Source tests establish behavior in isolation; deployed continuity remains
subject to the [validation record](validation.md).

## MCP backend isolation

Both NOA adapters now package the HTTP MCP backend beside its trusted receiver:
`envoy` for Envoy or `noa-mcp-host` for SHADi. The backend binds only
`127.0.0.1:8001`; there is no separate `noa-mcp` workload/Service in assembled
Minikube values. The trusted receiver uses that loopback endpoint. Compose uses the
same boundary through an unprivileged `mcp-network` namespace anchor.

A one-shot init loader attaches the [MCP ingress guard](../../../../backend/bpf/mcp_ingress/README.md)
to every external interface before receiver/backend startup. The loader runs as root
with `BPF`, `NET_ADMIN` and unconfined seccomp/AppArmor. Running application containers
receive neither capability. The loader receives no host network or host filesystem mount. The program remains attached after the loader exits;
application containers drop all capabilities and disable privilege escalation.
Load or attach failure stops startup. A replacement Pod/network namespace runs the
loader again.

The supported packet profile is ordinary IPv4. The guard denies external TCP/8001,
IPv6, VLAN-tagged frames, IPv4 fragments and IPv4 options. Other IPv4 ports and ARP
remain available. This protects the backend path; it does not inspect tool content,
apply CF dispositions or restrict unrelated egress. Trusted-receiver compromise and
node administrators remain outside the boundary.

`NOA_K8S_IMAGE_MCP_GUARD` selects the local Kubernetes guard image; Compose uses
`MCP_GUARD_IMAGE`. The default is `ioc-mcp-ingress-guard:dev`. Rebuild this helper
with the demo artifacts. The isolated kernel evidence is
`integration-results/mcp-ingress-guard-20261027/evidence.json`; it covers direct-IP
blocking against a wildcard test server, loopback/receiver success, failed unprivileged
detach and persistence after application restart. It is not live NOA/CF qualification.
The [validation record](validation.md) owns deployment results for the changed packaging.

## Helm lifecycle

The lifecycle assembles public chart values from the shared sources and selected
adapter. `make demo ... action=config` renders the demo/platform manifests,
including the selected gateway or SHADi workloads. It does not render the separate
Istio/operator releases, the qualified bundle or the injected workload resources;
those are prepared during startup.
The base chart alone is infrastructure input; use the lifecycle for adapter-aware
configuration, credential preparation, bootstrap and operator installation.
Startup reuses a profile whose Host, Kubelet and APIServer are running and whose
Kubeconfig is configured; other states invoke Minikube startup. This avoids
restarting the container runtime and control plane during an ordinary upgrade.
Envoy startup retrieves the pinned Istio charts and requires access to their
official chart repository.

Fixed CF/OXP, telemetry and UI Deployments, Services and initialization Jobs live
in ordinary Helm templates. `values.yaml` contains image/public settings and the
NOA app baselines needed by the two adapter overlays. `chart_values.py` selects
those overlays; it no longer constructs platform resources or mutates fixed
infrastructure pod specifications. Chart-owned SQL, scripts and configuration
live in `helm/files/`.

The chart accepts repository/tag selectors and `credentialsSecret`. It never emits
credential values. The operator uses the proxy chart with `operator.enabled=true`
and `runtime.enabled=false` in a separate release. Existing resources
must belong to this demo/release; ownership conflicts fail before installation.
Installation resolves one configuration for both chart rendering and Helm. Before
any retry or adoption, it checks every existing resource for the complete Helm
release name, namespace and manager, or the legacy `ioc.cisco.com/demo=noa-minikube`
marker without conflicting ownership. Unmarked name collisions are refused.
Legacy metadata migration uses the observed UID and resource version; resources
already owned by the release need no ownership patch.

Helm performs the upgrade with its three-way merge, preserving operator additions
to workload templates. The launcher does not simulate an upgrade with JSON merge
patches. Rendering and ownership checks precede mutations; Kubernetes admission
validation occurs during the actual Helm operation.

The opt-in Helm/API regression uses a temporary namespace and zero-replica
fixtures, without CF/OXP or LLM requests. With the qualification profile running:

```sh
TEST_NOA_HELM_KUBECONTEXT=ioc-istio-qualification \
  python3 -m unittest tests.demos.minikube.test_helm_integration -v
```

| Resource | Scope |
|---|---|
| Minikube context | `ioc-istio-qualification` |
| Demo/platform workloads | `ioc-noa-demo` |
| Operator/local registry | `ioc-noa-operator` |
| Database storage | Four retained PVCs, Helm `keep` policy |

Initialization belongs to three Helm-owned Jobs: `demo-postgres-init-*` ensures
`cfn_mgmt`, `cfn_audit` and `cognition_store` exist, while `oxp-clickhouse-init-*`
and `oxp-rabbitmq-init-*` retain the existing OTLP columns and broker bridge.
Each Job has a 900-second deadline and two retries. Its name hashes the rendered
Pod template and script/config contents, so unchanged reruns reuse the completed
Job; changing an image, Secret reference or script creates a new Job instead of
patching an immutable Pod template. A repeated deployment retries only selected
terminal failed initialization Jobs already owned by this demo's Helm release.
Deletion checks the observed UID and resource version, then waits up to 60 seconds
for removal before Helm recreates the Job; completed and running Jobs are reused.
Ownership or concurrent-update conflicts stop the attempt. Database creation and
schema DDL are idempotent.

CF management, CFN and OXP init containers wait for the named databases before
starting their own migrations. Collector waits for ClickHouse; exporter and
analysis workers wait for the three OTLP materialized columns. Setup waits for
Job completion and reports failed Jobs immediately. It does not use SQL over
`kubectl exec` or unconditional rollout restarts as an initialization policy.

Mounted configuration changes replace the affected Pods through checksums.
The CE checksum also includes the MAS ID, and gateway checksums include their
rendered routes. Native Envoy NOA processes mount the shared execution wrapper
from `demos/docker-compose/noa/runtime/noa_demo/execution.py`; the chart's
`helm/files/execution.py` symlink keeps that source canonical. Helm packages the
linked file contents, so a packaged chart remains self-contained. Wrapper changes
replace the native app Pods. SHADi certificate rotation still restarts only its
credential consumers when a new certificate generation is created.

Mediation-core startup, readiness and liveness probe `/v1/settings`. This endpoint
remains available independently of audit storage; a failed journal read or inactive
internal store does not make Kubernetes restart the settings/control API.

`down` scales only NOA execution to zero and retains CF/OXP/audit/Explorer and data.
The selected adapter's Helm release removes the previous adapter path on the next
`up`, without deleting shared data. CFN workspace binding/restart precedes CE use.

## OXP analysis capacity

The default setup includes the Management UI, RabbitMQ, ClickHouse bridge/binding
initialization and all eight OXP analysis workers, matching Compose. Optional
external MLflow/provider services must be reachable if configured. `MCE_CONFIG_FILE`
selects a public configuration file; relative paths resolve against
`DEMO_CFN_DEPLOYMENT_ROOT` (the CF Compose directory), and absolute paths also work.
Its contents enter the platform ConfigMap at `/claris/mce_config.yaml`; keep
credentials in the worker Secret. Without an override, the bundled public MCE
configuration is used. `ANOMALY_CONFIG_FILE`, `CONSISTENCY_CONFIG_FILE` and
`NORMAL_BEHAVIOUR_CONFIG_FILE` preserve their Compose meaning as paths inside the
analysis image; they do not add host-file mounts.

With analysis enabled, RabbitMQ recreates the ClickHouse `claris` exchange,
`new_session_in` queue and binding in a bounded local `postStart` hook on every
broker start. It does not depend on an already-completed initialization Job or
wait for a worker before exposing the Service. The broker remains ephemeral:
this repairs topology after restart, not durability of queued messages. Shared
database PVCs are unchanged. The reduced profile omits this hook and suspends the
binding Job.

The configured `EMBEDDING_MODEL` must be authorized for the worker's provider key.
A running worker or an HTTP-200 API response is not semantic qualification;
see [measured validation and analysis limits](validation.md).

For an enforcement-only test on a memory-constrained host, explicitly set:

```sh
NOA_K8S_ANALYSIS_WORKERS=false make demo name=noa adapter=envoy infra=mini-kube action=up
```

This omits only analysis workers and suspends their queue-binding Job. Broker, UI,
telemetry, CE, OXP API and native enforcement remain. It does not qualify analysis.
The full stack can need more than the profile's starting 8 GiB; published amd64
workers require emulation on ARM. Do not infer production capacity from this demo.
The measured full-stack qualification used 8 CPUs/10 GiB. Neo4j's chart memory
limit is 1 GiB after a captured OOM at 512 MiB; see the [validation record](validation.md)
for the workload and remaining analysis limits.

The 2026-10-27 Envoy requalification additionally used an owner-approved
ClickHouse diagnostic patch: CPU limit 2, 5s probe timeouts and a startup probe;
its 1 GiB memory limit stayed unchanged. This patch is local to that profile,
not a new chart default. Check the effective Docker node limits after recovery:
Minikube can retain older limits despite new `start` arguments. The passing run
verified 10 GiB/8 CPUs on the actual container. Failed lower-capacity runs and
the exact patch are recorded in [validation](validation.md#full-noa-requalification-2026-10-27).

Dotenv quotes, escapes and comments use the same literal reader as Compose.
Shell substitutions and variable references remain data. See the [Compose dotenv
syntax](https://docs.docker.com/compose/how-tos/environment-variables/variable-interpolation/#env-file-syntax)
for quoting and comment examples; interpolation is deliberately not performed by
this reader.
