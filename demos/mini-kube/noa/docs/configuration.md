# Native Minikube configuration

Environment precedence is the native `config/.env` (or the explicitly selected
`NOA_K8S_LLM_ENV` file), then shell values. Files are parsed as literal data.
CF deployment and Docker demo environment files are never loaded implicitly.
Minikube owns its application, UI, provisioning, verification and Helm assets.
Native defaults live in
`config/defaults.json` and `helm/values.yaml`.

The full native stack reserves 8 CPUs and 10 GiB for its Docker-backed Minikube
node. Docker Desktop needs additional memory outside that node. The launcher
raises smaller existing profile limits without recreating the node or its data;
the former 6 CPU/8 GiB limits caused API timeouts under the Envoy workload.
ClickHouse has a 2 GiB memory limit for trace ingestion and evidence queries.
The collector buffers at most 64 ClickHouse export requests with one consumer
and retries transient failures for up to 60 seconds. This queue is in memory;
it does not provide durable trace storage across collector restarts.

`DEMO_ADAPTER=envoy|shadi`, `DEMO_IMAGES=local|pull` and `DEMO_BUILD=true|false`
select the adapter and image lifecycle. `NOA_K8S_IMAGE_<COMPONENT>` overrides a
component's full image reference, including `SHADI_HOST`, `SLIM_MCP_HOST`,
`SHADI_VERIFIER`, `OPERATOR`, `MCP_GUARD`, `PLUGIN` and `WASM`. The shared release
image selector handles published tags and explicit immutable digests. Rendering
never acquires images. Local build defaults use `ioc-noa-mini-kube-<component>`
repositories so native artifacts cannot replace Docker demo images. Explicit
canonical image references and `NOA_K8S_IMAGE_*` references remain owner choices;
using the same explicit tag for two different build targets replaces that tag.
Published pull references keep the selected release registry and tags.
Envoy reuses exact digest qualification or automatically
runs an isolated ABI test before enrollment. Its fixture uses only the pinned Go
container and cached private modules (`NOA_K8S_GO_MODULE_CACHE`, otherwise
`$GOPATH/pkg/mod` or `~/go/pkg/mod`); it is never shipped in application images.
Activation requires the loaded qualified artifacts under
immutable digests. Local operator packaging includes the pinned `ioc-shadi-identity`
helper from the public operator Dockerfile’s `identity-build` target. The helper
is extracted from that build’s immutable image ID without starting its container;
the operator retains the cached, network-isolated private Go build. Envoy does not
build the trusted SHADi transport host.

`NOA_K8S_PROFILE` selects an isolated `ioc-noa-*` profile; it never follows the
current kubectl context. `KUBECONFIG` is inherited by the Kubernetes CLI processes;
export an independent absolute path in the shell before invoking `make demo`.
Putting `KUBECONFIG` in the parsed native `.env` does not export it to those
processes. New profiles use Calico, six CPUs and eight GiB. The full
OXP analysis stack can need additional capacity. `NOA_K8S_ANALYSIS_WORKERS=false`
omits only analysis workers; it preserves CFN, OXP API, broker, stores, SDK,
Observe collector and CE. `MCE_CONFIG_FILE` and worker queue/concurrency settings
remain native public platform values. Initialization Jobs are bounded and content
addressed; workload init containers wait for their database/schema prerequisites.

The application namespace is `ioc-noa-demo`; the operator/registry namespace is
`ioc-noa-operator`. Helm owns application resources, accounts, persistent stores
and initialization. The operator owns generated native adapters and grants.
During management bootstrap, OXP process readiness uses `/docs` while the
protected applications remain stopped. Once a real canonical MAS ID exists,
its startup/readiness probes query the real Cognition Store findings endpoint
with that URL-encoded ID and `limit=1`, using a finite five-second timeout. The
launcher waits for this store-dependent readiness before CE association and
application activation. Liveness remains process-only; CE deadlines and
fail-closed behavior are unchanged. No placeholder MAS or business event is
created to warm the dependency.
At each protected Envoy installation/update, the launcher discovers the selected
cluster's `default/kubernetes` Service and ready EndpointSlices. Its existing
moderator egress policy receives exact API address CIDRs and the discovered
backend TCP port, including a Service-to-endpoint port translation. No API port
or address setup file is required. Invalid or unavailable discovery stops the
install before Helm changes; offline template and doctor rendering need no API
connection.
Canonical ConfigMaps named `noa-identities` contain `identity.yaml`, the exact
namespace and adapter under the protected identity label. The operator has no
CFN setup/read access and no CASA CRD dependency.

`DEMO_IDENTITY_FILE` selects a complete canonical artifact for attach. It is
internally exposed as `ADAPTER_IDENTITY_CONFIG`. Use exact
`kubernetes:ioc-noa-demo/Deployment:<name>` references. Both adapters adopt all
six workloads: `noa` is always the caller, `noa-moderator` is always the moderator,
followed by the three specialists and `noa-mcp`. The same owner YAML remains valid
through adapter switches; planner execution shares the moderator identity.
`external_destinations` supplies the separate provider ID.
`DEMO_IDENTITY_DIRECTORY` selects the absolute directory for explicitly provisioned
artifacts. The default directory is scoped only to profile and uses receipt v2.
The receipt binds canonical identity and the shared policy, independently of the
adapter. Legacy per-adapter receipts are rejected without creating new records.
Receipt-backed
recovery uses the exact `DEMO_RECOVER_MAS_ID`; it never joins names or endpoints.

The native CE source policy uses explicit local role tokens in
`helm/files/config.json`; binding replaces only source/destination IDs. Canonical
CFN provisioning consumes the independent native policy template
`helm/files/provision-policy.json`. Policy text and regular expressions are not
rewritten. The CE policy is derived from these canonical IDs; inherited
`DEMO_CONTENT_CONFIG` overrides are rejected before provisioning or deployment.
Successful activation persists the exact owner artifact selection per profile. Later lifecycle actions reuse it before considering generated artifacts;
inspection and build commands never publish a new selection.
A failed initial activation can resume automatically only when its local scoped
provisioning receipt, every artifact hash and the current protected identity
ConfigMap match exactly. Foreign, incomplete or changed records require an
explicit complete owner artifact. Recovery performs no registry lookup and
publishes no saved selection. The launcher commits that selection only after
fresh nonrevoked grants cover the current physical participants, including the
SHADi verifier. Supported Envoy routes can have valid grants while opaque HTTPS
remains explicitly unsupported; this does not turn partial coverage into full
qualification. The thin Envoy caller has no governed routes: it retains full
proxy/Pod admission, with zero mediated routes and explicit
`NoSupportedMediatedConnection` coverage. Its HTTP forwarding preserves request
bytes, trace headers, downstream status and errors without business retries.

SHADi applications run as UID/GID `65532`, matching their trusted hosts so
they can use the private `0600` Unix sockets. A filesystem group alone does
not grant access to these owner-only sockets.
The caller application's readiness is local; the trusted host separately checks
its transport. It does not probe the moderator over an unmediated HTTP route.
The launcher allows up to ten minutes per SHADi workload rollout, including
kubelet restart backoff while downstream receivers start; readiness and current
physical grants must still pass before activation is reported as successful.

The SHADi verifier propagates a unique trace for each test request and reads
all matching journal pages. It checks linked authorization/reply records and
independent application counters without waiting for later span export. The CE
still requires its configured pre-call context before granting a call.

LLM/database credentials live in Kubernetes Secrets outside Helm values and
rendered public configuration. Application settings use references to
`demo-credentials`; OXP workers use `demo-worker-env`. Enforcement settings are
owned by the generated adapter, never application environment overrides.
`AUDIT_PERSISTENCE_MODE` configures the existing shared core. CFN audit ingestion
remains a separate contract.

`NOA_K8S_JOURNAL_TLS=true` uses existing server and per-writer journal Secrets for
the Envoy profile. Supply `noa-journal-server` and `noa-journal-<deployment>` with
the configured trust root and writer URI SAN. The launcher references those
credentials and never issues them. Automatic adapter PKI is owned by the shared
operator's installation signer. Journal TLS is separately qualified from request
mediation, physical source protection and canonical identity propagation.

Physical Pod names use the Compose container-name pattern, configured by
`DEMO_CONTAINER_PREFIX` (default `ioc-scale-demo-noa`, 1–27 lowercase DNS-label
characters). Helm uses `deploymentPrefix`. This setting is part of the explicit
workload identity/provisioning inputs. Changing it on an existing installation
requires retiring the old generation and supplying new exact workload refs with
the same canonical IDs; see [resource naming](../README.md#names-shared-with-compose).
