# Explicit Kubernetes deployment: Envoy or SHADi

**Production boundary and current gap:** production audit records go to CFN, with no proxy-owned
UI or database. The Explorer/internal PostgreSQL options serve local debugging. Current defaults
use `AUDIT_PERSISTENCE_MODE_INTERNAL`, `postgres.enabled=true` and `frontend.enabled=false`;
CFN delivery is not implemented. No-DB rendering is supported but does not prove remote audit
persistence. `hck.2`/`hck.3` and `vpf.2` track the CFN contract/client and qualified production profile.

This chart selects `adapter: envoy` (default) or `adapter: shadi`. Envoy retains the explicit
deployment selected by ADR 0035; SHADi deploys the Go sender authorization service defined in
[ADR 0041](../../../docs/decisions/0041-shadi-sender-verifier-replaces-slim-relay.md). It follows the sibling
`ioc-proxy` chart conventions for release labels, image overrides, ConfigMaps, Deployments,
Services and PostgreSQL storage. By default it installs no operator or CRDs.
`operator.enabled=true` adds the [optional Istio workload adoption operator](operator.md)
from `templates/operator`. Istio, the CASA CRD and a qualified release bundle remain
external prerequisites. The chart installs no admission webhook or CF trace exporter.
The optional MCP ingress guard below installs a scoped eBPF init loader.
The explorer UI with runtime settings is optional and
disabled by default; see [frontend](../../../frontend/README.md).

`runtime.enabled=true` keeps the existing adapter/journal stack. Set it to `false`
with `operator.enabled=true` for an operator-only installation. All operator
configuration is under `operator`; it is not a separate chart or Helm dependency.
See [CRD ownership and migration](operator.md#crd-ownership-and-chart-migration)
before upgrading an existing standalone operator release.

Native Helm runtime image overrides use `images.<component>.repository`, `tag` and `pullPolicy`;
the optional operator uses `operator.image`. Source defaults
select published GHCR `latest`; release preparation pins immutable tags/digests. For the repository's
demo, runtime Compose and Minikube `images=local|pull` selectors, see [image selection](../../images.md).

In Envoy mode the proxy pod contains Envoy contrib 1.38.0. Init containers install the matching Go mediation
filter and Rust traceparent Wasm module. An optional `application` container places the workload
in the same pod explicitly. Envoy loads Wasm, then Go, then router on both listeners. This is
declarative sidecar composition, not mutation of an existing Deployment.

The chart requires a real CF endpoint. It has no CF fixture or simulated disposition service, and CF TLS is on unless
`proxy.cfAllowPlaintext` is set, which only the local Minikube values do. CF owns CE selection and orchestration; the proxy only calls the published
`ioc.cf.enforcement.v1.GetDisposition` contract. The mediation-core owns audit schema and PostgreSQL
access. Envoy appends final records over the existing `ioc.proxy.v1` journal using mTLS and a
mediation-core-authorized client URI SAN.

CF and OXP remain external in both modes. The SHADi runtime installs no Envoy, plugins, SLIM node,
trusted application hosts or application containers. Its private mTLS verifier authorizes
already-integrated hosts; installing the chart alone does not govern arbitrary application traffic.
Host-side instrumentation publishes activity to OXP outside this chart.

## Proxy logs

Both adapters support `proxy.logging.format=console|json` (default `console`),
`proxy.logging.level` (default `info`) and `proxy.logging.noColor` (default `false`).
For structured collection, set `proxy.logging.format=json` in your values file.
These settings configure Go proxy logs independently of Envoy's native log level.
See [operational events](../../../docs/specs/request-log.md#operational-console-logs)
and the [workflow diagrams](../../../docs/specs/proxy-workflows.md).
## SHADi mode

Configure the shared `proxy.cfAddress`, capture settings and `journal.*` inputs as for Envoy.
SHADi requires `proxy.failurePosture=fail_closed` and a positive `proxy.cfTimeout` below four
seconds, expressed in `s` or `ms` (e.g. `2s`, `500ms`). The current Go runtime validates the full
host/route identity registry at startup; Helm rejects invalid JSON and empty/malformed arrays.

```sh
helm upgrade --install ep deployments/helm/ioc-enforcement-proxy \
  --kube-context <context> --namespace enforcement \
  -f deployment-values.yaml --set adapter=shadi \
  --set shadi.tlsSecret=verifier-server \
  --set-file shadi.config=registered-hosts.json
```

`examples/shadi-hosts.json` shows the structure only: replace all example MAS, DID, SLIM and
certificate identities before use. The existing `shadi.tlsSecret` needs `ca.crt`, `tls.crt`,
`tls.key`; its server DNS SAN must match the verifier Service name used by trusted hosts.
The host client URI SAN must match its registry entry. Host-facing server credentials and
`journal.clientSecret` are mounted separately; authorize that journal client's URI SAN in
`journal.writerIdentities`. No Secrets or private keys are generated by the chart.

The verifier Service is `<fullname>-shadi:8443`. Its TCP probes check listener availability,
not CF/journal health. CF TLS uses the runtime's system trust store. The optional UI is shared
with Envoy. It defaults to same-origin `/api`, with Nginx forwarding to the mediation-core
Service. Set `frontend.apiUpstreamUrl` only to override that server-side target; settings PATCH
requests need no additional backend CORS.

Switching adapters preserves shared mediation-core/database/UI names and PVC identity, but requires
an operator-controlled application cutover. A Helm upgrade does not repoint Envoy clients or
install verifier hooks in hosts. The `application` container option is Envoy-only and is rejected
in SHADi mode. Neither mode installs CF or OXP, and no Kubernetes runtime qualification is
implied by successful template/lint tests.

## Render and package validation

The audit Deployment/Service is `<fullname>-mediation-core`. Configure its image
through `images.mediationCore` and resources through `mediationCore.resources`.
The release preparer accepts `--mediation-core-image` and `--mediation-core-digest`;
the previous image flags and Helm keys are retired. Local builds use
`ioc-scaling-enforcement-mediation:dev`; CI targets `ghcr.io/cisco-eti/ioc-scaling-enforcement-mediation`.
The rename preserves journal/BFF ports, wire contracts and database ownership.

The source `values.yaml` defines seven enforcement GHCR image references with `latest`
and `pullPolicy: Always` so new Pods resolve the current tag.
CI release packaging replaces those tags with the release's immutable tag and digest.
Configure `imagePullSecrets` to read the private packages.

Local Minikube tags are separate in [`../../local/minikube/values.yaml`](../../local/minikube/values.yaml).
The Minikube helper applies that file before deployment-specific values, so an explicit
operator override takes precedence. Local Compose is a separate development runtime in
[`../../compose/enforcement-proxy-runtime`](../../compose/enforcement-proxy-runtime).

From the repository root:

```sh
export GITHUB_TOKEN # read access to the pinned private CF module
make kubernetes-images
make helm-lint
make helm-template > /tmp/enforcement-proxy.yaml
```

`make kubernetes-images` builds local Minikube images. The lint/template commands use
the source chart's GHCR defaults and validate both modes offline. To render local images
directly with Helm, add `-f deployments/local/minikube/values.yaml`. These commands do
not qualify runtime behavior or publish images.

## OCI releases

After the required checks pass on `main`, CI publishes an immutable chart release to
`oci://ghcr.io/cisco-eti/charts/ioc-enforcement-proxy`. Each published chart carries the
date-SHA image tag and immutable image digest from its release run for the mediation-core, Go sidecar,
Wasm installer, SHADi verifier, frontend, optional operator and MCP ingress guard; it never
uses `latest` for those defaults. List available chart versions, choose one, then install it with
the deployment-specific configuration and Secrets described below:

```sh
helm show chart oci://ghcr.io/cisco-eti/charts/ioc-enforcement-proxy
helm upgrade --install enforcement-proxy \
  oci://ghcr.io/cisco-eti/charts/ioc-enforcement-proxy \
  --version 0.1.0-YYYYMMDD.SHA \
  --namespace ioc-system --create-namespace \
  --values deployment-values.yaml
```

For Minikube, see [`deployments/local/minikube`](../../local/minikube/README.md). With the
`ioc-scale-cf-deployment` stack running on the same host, one command builds, loads, creates the
throwaway Secrets, installs and waits:

```sh
make minikube-run                 # Envoy; add adapter=shadi for the verifier. Ends by forwarding
                                  # the UI, BFF and adapter on the CF stack's host ports (Ctrl-C stops)
make minikube-forward             # just the forwards; KUBERNETES_FORWARD=false skips them in run
make minikube-down                # helm uninstall retains PVC, helper Secrets and namespace
                                 # KUBERNETES_PURGE=true explicitly deletes them
```

`make minikube-images`, `minikube-load`, `minikube-secrets`, `minikube-deploy`, `minikube-status`
run the single steps. `KUBERNETES_VALUES` is optional and applied last. The local values point CF at
`host.minikube.internal:9003` and set `proxy.cfAllowPlaintext=true`; they are not for any real cluster.
The Secrets and certificates are throwaway, are never overwritten, and are not production material.

The default chart refuses to render until `proxy.cfAddress`, `proxy.envoyConfig` and
`proxy.sidecarSpec` are supplied. The example files demonstrate downstream mTLS, exact source URI
SAN binding, a named upstream cluster and validated upstream TLS. Replace every example identity,
endpoint, path and trust root before deployment. Keep the Go filter immediately before router and
the Wasm filter before Go on both listeners.

## Explicit application sidecar

Set `application` to a Kubernetes container spec to place the workload beside Envoy:

```yaml
application:
  name: application
  image: registry.example.org/my-app:reviewed-version
  ports:
    - name: application
      containerPort: 8080
  resources:
    requests: {cpu: 100m, memory: 128Mi}
    limits: {cpu: 500m, memory: 256Mi}
  securityContext:
    allowPrivilegeEscalation: false
```

Configure the inbound Envoy cluster to reach `127.0.0.1:<application-port>`. Repoint callers to
the proxy Service. For outbound mediation, configure the application to call `127.0.0.1:18081`
and define the intended peer as a fixed Envoy cluster. The chart installs no iptables redirect or
transparent steering. A process that can reach the application port directly can bypass mediation;
network isolation is a deployment responsibility. For scoped adoption of existing
Deployments through Istio injection, select the [optional operator](operator.md).

### Optional MCP ingress guard

For an MCP backend colocated with Envoy, set `mcpIngressGuard.enabled=true` and
supply its complete `application` container spec. Bind the backend to
`127.0.0.1:8001` and configure Envoy's upstream cluster for that same endpoint.
The chart rejects enabling this option without an Envoy runtime and application,
or with privileged application settings. It drops all application capabilities
and denies privilege escalation.

The `mcp-ingress-guard` init container uses `images.mcpGuard` and attaches the
[kernel guard](../../../backend/bpf/mcp_ingress/README.md) before application
startup. Only that init container receives `BPF`/`NET_ADMIN` and unconfined
seccomp/AppArmor; it uses no host network or host mounts. Loading failure stops
startup. External TCP/8001, IPv6, VLAN, fragments and IPv4 options are denied;
ordinary IPv4 gateway traffic and loopback remain available. The program remains
attached after init exits and across application restarts.

This option protects the specified backend ingress path. It does not install a
SHADi application host, protect external upstreams or provide universal egress
control. The SHADi verifier-only package rejects it; the NOA SHADi demo separately
colocates its backend and native receiver. Leave it disabled for applications
that do not use this MCP network boundary.

## Container environment

Non-secret environment is rendered into one ConfigMap per component and read with `envFrom`, so the
runtime Deployments carry no inline `env` values (`templates/configmap-env-*.yaml`):

| ConfigMap | Read by | Holds |
|---|---|---|
| `<fullname>-proxy-env` (Envoy) | Envoy container | `CF_ENFORCEMENT_*`, `ENFORCEMENT_FAILURE_POSTURE`, `MAX_MEDIATED_BODY_BYTES`, `AUDIT_CAPTURE_MAX_BYTES`, `AUDIT_REDACT_PATTERNS`, `AUDIT_JOURNAL_*` |
| `<fullname>-shadi-env` (SHADi) | verifier container | the same settings, with `ENFORCEMENT_FAILURE_POSTURE=fail_closed`, plus `SHADI_VERIFIER_*` |
| `<fullname>-mediation-core-env` | mediation-core | `DB_*` (when `postgres.enabled`), `BFF_GRPC_*`, `AUDIT_PERSISTENCE_MODE` |
| `<fullname>-frontend-env` (`frontend.enabled`) | frontend | `PUBLIC_API_BASE_URL`, `API_UPSTREAM_URL` |

Values come from `values.yaml`; set them there, not by editing the ConfigMaps. `DB_PASSWORD` stays a
`secretKeyRef` into the database Secret, and certificates and keys remain Secret volume mounts.
The `wait-for-postgres` init container keeps its own inline `DB_HOST`. `<fullname>-config` is
separate and holds the files (`envoy.yaml`, `sidecar-spec.yaml` or the SHADi `config.json`).
The variable names match the `ioc-scale-cf-deployment` Compose stack. This chart keeps journal mTLS on
and has no `AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL`. CF TLS is also on, unless `proxy.cfAllowPlaintext=true`
(local development against that stack's plaintext CF only; the Minikube values set it).

## Required Secrets

The chart references Secrets by name and never creates credential values:

| Secret (default with `fullnameOverride=ep`) | Required keys |
|---|---|
| `ep-database` | `password` |
| `ep-journal-server` | `ca.crt`, `tls.crt`, `tls.key`; server DNS SAN matches `journal.serverName` |
| `ep-journal-client` | `ca.crt`, `tls.crt`, `tls.key`; client URI SAN appears in `journal.writerIdentities` |
| workload TLS Secret | `ca.crt`, `tls.crt`, `tls.key`; listener identity and peer trust used by the supplied Envoy config |

Certificates must carry the correct client/server usages. Journal mTLS and CF TLS cannot be
disabled through this chart. The current runtime uses the operating-system trust store for CF;
the CF server certificate must chain to a trusted CA.

## Install

Create the namespace and Secrets first, then render and perform a server-side dry run:

```sh
helm template ep deployments/helm/ioc-enforcement-proxy \
  --namespace enforcement \
  --set fullnameOverride=ep \
  --set proxy.cfAddress=cf.example.org:443 \
  --set proxy.tlsSecret=workload-tls \
  --set-file proxy.envoyConfig=deployments/helm/ioc-enforcement-proxy/examples/envoy.yaml \
  --set-file proxy.sidecarSpec=deployments/helm/ioc-enforcement-proxy/examples/sidecar-spec.yaml \
  > /tmp/ep.yaml
kubectl --context <context> -n enforcement apply --dry-run=server -f /tmp/ep.yaml
helm install ep deployments/helm/ioc-enforcement-proxy \
  --kube-context <context> --namespace enforcement -f <deployment-values.yaml>
```

The default PostgreSQL PVC is 1 GiB with the cluster default StorageClass. Set capacity and class
explicitly for adoption. PostgreSQL uses `Recreate` to prevent concurrent writers on one volume.
Backups, retention, network policy and external certificate rotation remain deployment duties.
The PVC has `helm.sh/resource-policy: keep`, so uninstall retains it. Reinstalling
with the same release name/namespace can reuse it; retain the database Secret as
well. Existing releases need an upgrade to this chart before uninstall to record
the retention policy in Helm's manifest. Explicitly delete retained PVCs when
retiring their data; the local helper does this only with `KUBERNETES_PURGE=true`.
Changes to file or environment ConfigMaps roll the pods that read them (a `checksum/config` or `checksum/env`
annotation); Secret changes require a controlled rollout, during which the in-memory journal
queue can lose records.

Envoy listener TCP readiness means the process has bound a listener; it does not certify CF or
journal health. The mediation-core waits for PostgreSQL only when booting with internal storage.
Its readiness probe queries settings, so NONE/CFN do not depend on database availability.
A ready mediation-core is not proof of successful audit persistence. A CF outage must exercise
the configured failure posture instead of removing Envoy from service.

## Journal credential rotation and restart

The shared chart already requires journal mTLS. It mounts separate server and
writer Secrets read-only, with `0440` projection, UID and primary group `65532`
and `fsGroup=65532`; the application
container does not receive the journal mount. Issuance and signing-key custody
belong to the deployment's PKI. Never place private keys in Helm values or release
annotations, and never put a CA signing key in a workload Secret.

For leaf rotation under the same trust root, issue the expected server DNS SAN
and client-auth writer URI SAN, preserving the authorized writer list. Prefer
new Secret names, then update `journal.serverSecret` and/or `journal.clientSecret`
in the deployment values and upgrade the release. A server reference change
rolls mediation-core; a client reference change rolls the selected Envoy or
SHADi verifier Deployment. It does not roll PostgreSQL or the other consumer.
The chart does not fetch Secret contents during rendering or generate credentials.

If updating a Secret in place, explicitly restart the affected process after
projection. The Go TLS configurations load credentials at startup; mounted bytes
alone do not replace credentials on established connections. Replacing a leaf
under the same CA does not revoke the old leaf. Revocation and CA rollover require
an externally coordinated trust-overlap procedure and is not established by the
leaf-rotation checks below. Workload admission and protected Pod approvals must
also follow the selected identity mode's own lifecycle.

Drain before planned replacement and verify acknowledged record IDs. Queue depth
alone excludes the record currently being delivered, so zero depth is not proof
of complete delivery. Observe delivery failures, drops, reachability and final
records through recovery. A restart can lose pending records; counters from a
terminated process can disappear too. The journal remains bounded, volatile and
best effort, without crash durability or a zero-loss promise.

The [2026-10-29 qualification](../../../demos/mini-kube/noa/docs/validation.md)
includes the actual shared chart's non-root journal server, mTLS authorization and
versioned server-Secret rollout. That isolated chart check uses `NONE`, no DB/UI
and zero proxy replicas; it does not qualify CF enforcement or CFN audit delivery.
Separate real NOA checks exercise all four writers, persistence, restarts,
bounded outage recovery and deliberate overflow/rollout loss.

## Runtime qualification required by ADR 0035

The `9xf.3` explicit-manifest increment is complete after a clean Kubernetes installation,
including a disclosed external contract fake, demonstrates its recorded acceptance criteria. The
broader December release and deployment-packaging gates (`58t.7` and `vpf`) additionally require a
clean installation against real CF and a production CE profile. That production qualification must
demonstrate all of the following with recorded versions and commands:

- a configured-path allow reaches an independently counted upstream exactly once;
- an explicit CF block returns the transport denial and does not reach upstream;
- a controlled real-CF unavailability exercises `fail_closed` and does not reach upstream;
- one expected final audit record exists for each request, with no duplicates;
- journal drop and delivery-failure counters remain zero and queue depth drains to zero;
- the running Envoy, Go filter, Wasm, mediation-core, CF and CE image versions are recorded.

The CF/CE deployment must be configured through its supported policy surface. Do not introduce a
proxy-owned fake CF or hard-code dispositions in this chart. The outage must be induced and restored
through the CF deployment's documented operational procedure, with approval from its owner. Keep
the independent upstream counter separate from proxy audit evidence.

This qualification covers configured, payload-visible HTTP routes only. It does not establish
automatic injection, arbitrary workload adoption, opaque TLS/CONNECT mediation, non-bypassability,
audit crash durability, full trace export or a latency SLO. The current CF contract is
reference-only under [ADR 0036](../../../docs/decisions/0036-cfn-enforcement-contract-v1.md);
do not add message bodies, unregistered metadata or tracing events to that request.

## Audit persistence settings

`mediationCore.auditPersistenceMode` sets `AUDIT_PERSISTENCE_MODE` at every backend boot;
the default is `AUDIT_PERSISTENCE_MODE_INTERNAL`. Other values are
`AUDIT_PERSISTENCE_MODE_CFN`, `AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN` and
`AUDIT_PERSISTENCE_MODE_NONE`. `GET /v1/settings` and `PATCH /v1/settings` read/update the
process-local mode until restart. There is no settings token or persisted override.
CFN audit-ingestion gRPC is pending: CFN-only currently stores nothing, and
internal-and-CFN currently stores only internally. See the [backend spec](../../../docs/specs/audit-persistence-settings.md).

For a database-free deployment, set `postgres.enabled=false` together with
`mediationCore.auditPersistenceMode=AUDIT_PERSISTENCE_MODE_NONE` or
`AUDIT_PERSISTENCE_MODE_CFN`. This omits PostgreSQL resources and the mediation-core database
Secret/environment/wait dependency. Readiness checks `/v1/settings`; history reads return 503
without a database. Enabling internal persistence requires a configured reachable PostgreSQL.
