# Explicit Kubernetes / Envoy deployment

This chart packages the Kubernetes/Envoy flavor selected by ADR 0035. It follows the sibling
`ioc-proxy` chart conventions for release labels, image overrides, ConfigMaps, Deployments,
Services and PostgreSQL storage. It installs no operator, CRDs, admission webhook, automatic
injection, Istio resources, eBPF or CF trace exporter. The read-only explorer UI is optional and
disabled by default; see [frontend](../../../frontend/README.md).

The proxy pod contains Envoy contrib 1.38.0. Init containers install the matching Go mediation
filter and Rust traceparent Wasm module. An optional `application` container places the workload
in the same pod explicitly. Envoy loads Wasm, then Go, then router on both listeners. This is
declarative sidecar composition, not mutation of an existing Deployment.

The chart requires a real CF endpoint. It has no CF fixture, simulated disposition service or
plaintext CF mode. CF owns CE selection and orchestration; the proxy only calls the published
`ioc.cf.enforcement.v1.GetDisposition` contract. The controller owns audit schema and PostgreSQL
access. Envoy appends final records over the existing `ioc.proxy.v1` journal using mTLS and a
controller-authorized client URI SAN.

## Render and package validation

From the repository root:

```sh
export GITHUB_TOKEN # read access to the pinned private CF module
make kubernetes-images
make helm-lint
make helm-template > /tmp/enforcement-proxy.yaml
```

These commands build the controller, Go filter and Wasm images, lint the chart, run its offline
contract tests and render the secure example. They do not qualify runtime behavior or publish
images. Make the images available on every schedulable node or override `images.*` with immutable
registry tags and configure `imagePullSecrets`.

## OCI releases

After the required checks pass on `main`, CI publishes an immutable chart release to
`oci://ghcr.io/cisco-eti/charts/ioc-enforcement-proxy`. Each published chart carries the
data-SHA image tag from its release run for the controller, Go sidecar and Wasm installer; it never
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

For Minikube, create the required Secrets and a deployment-specific values file first, then build,
load, install and wait for the release with one command:

```sh
make minikube-run \
  MINIKUBE_PROFILE=ioc-enforcement-test \
  KUBERNETES_NAMESPACE=ioc-enforcement \
  KUBERNETES_RELEASE=ep \
  KUBERNETES_VALUES=/absolute/path/to/deployment-values.yaml
```

`make minikube-deploy` skips the image build/load step, and `make minikube-load` loads already-built
local images. The values file must configure the real CF address and reference existing Secrets;
these targets do not install a CF fixture or create credentials.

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
network isolation is a deployment responsibility. Automatic injection remains the later `9xf.2`
increment.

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
Uninstalling the release removes chart-managed PVCs, so back up audit data first. ConfigMap changes
roll Envoy pods; Secret changes require a controlled rollout, during which the in-memory journal
queue can lose records.

Envoy listener TCP readiness means the process has bound a listener; it does not certify CF or
journal health. The controller waits for PostgreSQL readiness before it starts, and its own
readiness probe queries the database-backed BFF. A CF outage must exercise
the configured failure posture instead of removing Envoy from service.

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
- the running Envoy, Go filter, Wasm, controller, CF and CE image versions are recorded.

The CF/CE deployment must be configured through its supported policy surface. Do not introduce a
proxy-owned fake CF or hard-code dispositions in this chart. The outage must be induced and restored
through the CF deployment's documented operational procedure, with approval from its owner. Keep
the independent upstream counter separate from proxy audit evidence.

This qualification covers configured, payload-visible HTTP routes only. It does not establish
automatic injection, arbitrary workload adoption, opaque TLS/CONNECT mediation, non-bypassability,
audit crash durability, full trace export or a latency SLO. Direct-item-v1 remains blocked until CF
publishes its accepted contract; do not use unregistered metadata or tracing events as a substitute.
