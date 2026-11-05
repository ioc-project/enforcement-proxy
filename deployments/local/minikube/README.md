# Local Minikube controller installation

This installs the canonical identity controller in an existing Minikube profile.
Default workload/Service names use the `ioc-enforcement-proxy-` prefix with
`operator`, `mediation-core`, `explorer-ui` and `postgres` suffixes, matching the
Compose component pattern. See the [chart component names](../../helm/ioc-enforcement-proxy/README.md#component-names).
PVCs and Secrets retain their release names.
The same operator reconciles Envoy and SHADi identities; it generates adapter
resources, routes and credentials from scoped workloads and their supported
connection settings. It does not install a sample MAS or read CFN registrations.

Supply `KUBERNETES_VALUES` with the installation scope, qualified images/runtime
settings and `operator.identities`. Start from the structural
[identity configuration example](../../helm/ioc-enforcement-proxy/examples/automatic-identities.values.yaml)
and replace every placeholder with the owner's existing canonical IDs and exact
Kubernetes workload references. The local
[operator values](operator.values.yaml) provide reusable development settings.
Envoy also requires the installed Istio telemetry provider and qualified release
bundle. The selected workload namespaces must already exist.

```sh
make minikube-image-refs KUBERNETES_VALUES=/absolute/path/installation.yaml
make minikube-run KUBERNETES_VALUES=/absolute/path/installation.yaml
make minikube-status
make minikube-forward KUBERNETES_VALUES=/absolute/path/installation.yaml
```

`images=local|pull` selects local builds or qualified published images.
`build=false` reuses local images. Image inspection and Helm rendering do not
contact Docker or apply cluster resources. `run` prepares images, loads them,
installs the controller and waits for the release. Optional shared journal,
database and UI services use installation credentials; `secrets` prepares those
shared development inputs, rather than adapter host registries or route files.

The image list includes the explicit native SHADi host, MCP host and verifier
references in the rendered operator runtime ConfigMap, plus its optional MCP guard.
Supply qualified `repository@sha256:<digest>` references in `operator.runtime` and
use `images=pull build=false` to acquire and verify them in the Minikube engine.
With `images=local build=false`, those digest references must already exist in that
engine; Docker archive import cannot preserve repository digests. The helper never
builds or retags a digest reference.

Envoy's qualified release bundle is an existing protected cluster ConfigMap,
outside this Helm render. Its Istio proxy, Go/Wasm installer and guard images must
already be available to the workload nodes under their exact qualified references
(or pullable according to the bundle's policy). The offline image list does not
read that external bundle or claim to prepare it. The controller refuses adoption
until the actual native artifacts and physical Pods are qualified.

The controller qualifies each physical Pod and uses protected binding grants.
Both the verifier and trusted SHADi sender hosts enforce generation leases;
old or held allows cannot authorize a replacement generation. Unsupported or
incomplete workload integration remains inactive with an explicit reason.

`forward` exposes only the optional shared UI/BFF on loopback ports 9004/9005.
Generated adapters stay private to their adopted workloads. `uninstall` retains
application data; `KUBERNETES_PURGE=true` explicitly removes the selected shared
namespace and its retained data.

This profile uses development transport settings. Offline renderer/controller
and gate tests do not establish live Minikube qualification. Consult the
[adapter setup contract](../../../docs/specs/adapter-setup.md) for lifecycle,
revocation and acceptance requirements.
