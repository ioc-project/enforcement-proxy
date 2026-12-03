<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Native Minikube configuration

Environment precedence is the native `config/.env` (or the explicitly selected
`NOA_K8S_LLM_ENV` file), then shell values. Files are parsed as literal data.
CF deployment and Docker demo environment files are never loaded implicitly.
Minikube owns its application, UI, provisioning, verification and Helm assets.
Native defaults live in
`config/defaults.json` and `helm/values.yaml`.

The NOA base defaults to `ghcr.io/ioc-project/noa-trip-planner-a2a:latest` from the
[Cognition Fabric sample](https://github.com/ioc-project/cognition-fabric/tree/main/samples/noa-trip-planner-a2a),
requiring the publication introduced by [CF PR #189](https://github.com/ioc-project/cognition-fabric/pull/189).
Use `DEMO_MAS_IMAGE` or the higher-precedence `NOA_K8S_IMAGE_NOA` to select a tag or
digest. Update existing environment overrides when migrating from the OXP image.
Derived application images require the base image's `noa` user/group. The native
image loader pulls a missing base image but reuses a cached one; changing the
default does not force a refresh of an already cached `latest` tag.

The native SHADi wrapper binds the shared `noa_trip_planner.http_clients` model
factory to the generated Unix provider socket. Both moderator and specialist
clients retain upstream model configuration and Observe tracing; the wrapper
restores the original settings and closes its HTTP clients when the application
lifespan exits, including on startup failure.

The full native stack reserves 8 CPUs and 10 GiB for its Docker-backed Minikube
node. Docker Desktop needs additional memory outside that node. The launcher
raises smaller existing profile limits without recreating the node or its data;
the former 6 CPU/8 GiB limits caused API timeouts under the Envoy workload.
ClickHouse has a 2 GiB memory limit for trace ingestion and evidence queries.
The collector buffers at most 64 ClickHouse export requests with one consumer
and retries transient failures for up to 60 seconds. This queue is in memory;
it does not provide durable trace storage across collector restarts.

`DEMO_ADAPTER=envoy|shadi|openshell`, `DEMO_IMAGES=local|pull` and `DEMO_BUILD=true|false`
select the adapter and image lifecycle. `NOA_K8S_IMAGE_<COMPONENT>` overrides a
component's full image reference, including `SHADI_HOST`, `SLIM_MCP_HOST`,
`SHADI_VERIFIER`, `OPERATOR`, `MCP_GUARD`, `PLUGIN`, `WASM`, `OPENSHELL_MIDDLEWARE`
and `OPENSHELL_MAS`. The native OpenShell operator image also packages the pinned
CLI and tunnel helper used by its administrative client. The shared release
image selector handles published tags and explicit immutable digests. Rendering
never acquires images. Local build defaults use `ioc-noa-mini-kube-<component>`
repositories so native artifacts cannot replace Docker demo images. Explicit
canonical image references and `NOA_K8S_IMAGE_*` references remain owner choices;
using the same explicit tag for two different build targets replaces that tag.
Published pull references keep the selected release registry and tags.
Envoy reuses exact digest qualification or automatically
runs an isolated ABI test before enrollment. Its fixture uses only the pinned Go
container and cached public CF modules (`NOA_K8S_GO_MODULE_CACHE`, otherwise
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
processes. New profiles use containerd, Kubernetes 1.35.1, Calico, eight CPUs and ten GiB
inside the Docker-backed Minikube node. Envoy and SHADi require the runtime's
`K8S_POD_UID` CNI argument for the node guard; cri-dockerd omits it. The launcher
checks saved profile configuration even when stopped and refuses existing Docker
runtime profiles before starting or modifying them. Select a separate
`NOA_K8S_PROFILE=ioc-noa-<session>`; existing profiles and their data are preserved.
Direct native admission also verifies the running node uses containerd.
OpenShell additionally requires native Strict supplemental-group support.

Before installing the Envoy/SHADi node guard, the isolated Calico
`calico-config` ConfigMap's `cni_network_config` and the exact selected node
conflist (normally `/etc/cni/net.d/10-calico.conflist`) must declare
`cniVersion: "1.0.0"`. Back up the original chain, verify every installed plugin
supports that version, and preserve plugin order. Minikube's default Calico
`0.3.1` configuration is rejected by the guard installer before it writes any
credentials, binaries or chain changes. The guard supports `0.4.0`, `1.0.0` and
`1.1.0`; this native profile uses `1.0.0`. The launcher does not rewrite the CNI
chain or weaken Pod UID validation.

The demo-owned Istiod revision sets `env.ENABLE_100_CONTINUE_HEADERS: "false"`
in its Helm values. [Istio 1.30.2 declares this flag with a true default](https://github.com/istio/istio/blob/1.30.2/pilot/pkg/features/experimental.go#L163-L164).
Disabling it during generation prevents upstream `100 Continue` forwarding;
an EnvoyFilter protobuf `MERGE` with a false scalar cannot clear an existing true
value. Native qualification still checks every governed active HTTP connection
manager for `proxy_100_continue=false` and rejects incompatible active config.
Rerunning the demo's Istio installation updates its owned revision; qualification
must observe the resulting proxy configuration before granting native readiness.

The full SCOPE normalization stack can need additional capacity. `NOA_K8S_ANALYSIS_WORKERS=false`
omits only the normalization worker; it preserves CFN, SCOPE API, broker, stores, SDK,
Observe collector and CE. `NORM_MAX_INFLIGHT_MESSAGES` controls normalization
concurrency. MCE, embedding and the other retired workers are not deployed;
their former configuration and queue settings are ignored. Initialization Jobs are bounded and content
addressed; workload init containers wait for their database/schema prerequisites.

The Envoy demo profile defaults to `A2A_RESPONSE_ENABLED=false`. Its Helm policies
still select request evidence, so response enforcement must stay disabled until
they are migrated to `a2a_response_output` and qualified with a compatible Demo CE.
Existing owner files with an explicit `true` retain that override; remove it to
adopt the current default. Request enforcement is unchanged. The qualified SDK
output response profile is [NOA Compose](../../../docker-compose/noa/README.md).

`BOUNDARY_ACTIVITY_ENABLED=true` remains available for request boundary publication.
It is independent of the SDK-based response gate. Publication uses
`http://otel-collector.ioc-noa-demo.svc.cluster.local:4318/v1/traces`, with the
explicit local plaintext exception `BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL=true`.
`OTEL_SERVICE_NAME=noa-trip-planner-mas` matches the existing CE event-service
selector. If changing that logical service, set `CE_EVENT_SERVICE` consistently.
The hold/export/reserve/concurrency settings are `BOUNDARY_HOLD_TIMEOUT=5s`,
`BOUNDARY_EXPORT_TIMEOUT=1s`, `BOUNDARY_DECISION_RESERVE=1s` and
`BOUNDARY_MAX_CONCURRENT=32`. These values and the Envoy enable flags accept
explicit environment overrides. SHADi and OpenShell keep both response and
boundary publication disabled. No SDK or CFN changes are needed for the response
gate, but its matching Demo CE and output policy are required before enabling it.

The application namespace is `ioc-noa-demo`; the operator/registry namespace is
`ioc-noa-operator`. Helm owns application resources, accounts, persistent stores
and initialization. The operator owns generated native adapters and grants.
During management bootstrap, SCOPE API readiness uses `/docs` while the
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
`kubernetes:ioc-noa-demo/Deployment:<name>` references. Envoy and SHADi adopt all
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
all matching CFN audit pages. It checks linked authorization/reply records and
independent application counters without waiting for later span export. The CE
still requires its configured pre-call context before granting a call.

LLM/database credentials live in Kubernetes Secrets outside Helm values and
rendered public configuration. Application settings use references to
`demo-credentials`; SCOPE normalization uses `demo-worker-env`. Enforcement settings are
owned by the generated adapter, never application environment overrides.
Audit delivery shares the configured `CF_ENFORCEMENT_*` endpoint and authentication.
`AUDIT_QUEUE_CAPACITY` defaults to 256 and `AUDIT_RPC_TIMEOUT` to 2s. Queues are
volatile and best-effort. Successful committed CFN receipts establish reachability;
independent CFN readback establishes persisted evidence. Installation signers and
adapter credentials retain their existing ownership and lifecycle.

Physical Pod names use the Compose container-name pattern, configured by
`DEMO_CONTAINER_PREFIX` (default `ioc-scale-demo-noa`, 1–27 lowercase DNS-label
characters). Helm uses `deploymentPrefix`. This setting is part of the explicit
workload identity/provisioning inputs. Changing it on an existing installation
requires retiring the old generation and supplying new exact workload refs with
the same canonical IDs; see [resource naming](../README.md#names-shared-with-compose).

OpenShell retains the complete six-role owner artifact while projecting the five
sandbox identities into the protected source; `noa` is routing-only ingress.
Helm upgrades preserve verified controller-owned Service selectors and tunnel
ports. Completed `down` restores the recorded original Services only after
native retirement, zero source replicas and absence of source Pods. A local
recovery journal fences retries to the same source/binding UIDs; gateway state,
trust, canonical artifacts and CF/SCOPE data remain retained.
`HTTP_CA_FILE` points to the platform-injected supervisor CA bundle inside native
sandboxes. No source volume or key is added to application declarations.
`NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true` opts into controlled outages during full
verification; `NOA_OPENSHELL_LLM_RECEIPT_URL` selects an independent upstream
execution counter. Focused `mcp-verify` needs neither setting.

`NOA_K8S_APPLICATION_LLM_BASE_URL` optionally changes only the application's
`AI_GATEWAY_BASE_URL` connection declaration. CF/SCOPE services retain the primary
`AI_GATEWAY_BASE_URL`; this keeps an application-specific upstream receiver
independent from optional on-demand SCOPE API metric calls during qualification.
Normalization requires no LLM provider credentials.

### Envoy inspected provider TLS

Native Envoy setup derives `ioc.cisco.com/provider-tls-origination` from the configured real HTTPS
provider URL and steers the application to the same host/path over HTTP inside the protected Pod
path. The operator generates HTTP ServiceEntry transport steering and a workload-scoped
DestinationRule that originates TLS with system CA trust and exact SNI/SAN validation. The original
provider URL is bound into the physical generation. Business admission waits for active cluster
and TLS trust qualification. Direct opaque application HTTPS remains blocked. The routing-only
NOA caller reports zero business routes with `operationalOnly: true`; `/ask` stays an explicit
operational ingress capability rather than a fabricated A2A event.

### Model tool-result card formats

The demo model rule `NOA_LLM_SENSITIVE_DATA_EXPOSURE` recognizes 13–16 continuous
card digits or complete groups of four followed by one to four digits, separated
at every boundary by spaces or hyphens (including mixed spaces/hyphens). Arbitrary
partial groupings are outside this demo rule; it is not universal DLP. Passport,
password and decimal boundaries retain their existing behavior. This avoids
mistaking the numeric tail of a generated LangChain content-block UUID for a card
inside an otherwise neutral tool result. SDK events, Observe IDs and CE matching
remain unchanged. The same model rule is mirrored in Docker configuration and
native configuration/provisioning. Refresh binds the updated default policy to the existing explicit
canonical identity artifact; it does not create replacement identities or rewrite historical
provisioning receipt hashes.
