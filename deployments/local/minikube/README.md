<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Local Minikube controller installation

This installs the canonical identity controller in an existing Minikube profile.
The controller is named `ioc-enforcement-proxy-operator`, matching the Compose component pattern.
See the [chart component names](../../helm/ioc-enforcement-proxy/README.md#component-names).
Protected controller configuration and Secrets retain their installation scope.
The same operator reconciles Envoy, SHADi and opt-in OpenShell identities; it generates adapter
resources, routes and credentials from scoped workloads and their supported
connection settings. It does not install a sample MAS or read CFN registrations.

Supply `KUBERNETES_VALUES` with the installation scope, qualified images/runtime
settings and `operator.identities`. Start from the structural
[identity configuration example](../../helm/ioc-enforcement-proxy/examples/automatic-identities.values.yaml)
and replace every placeholder with the owner's existing canonical IDs and exact
Kubernetes workload references. The local
[operator values](operator.values.yaml) provide reusable development settings.
Envoy also requires the installed Istio telemetry provider and qualified release
bundle. The selected workload namespaces must already exist. For native OpenShell, use
a compatible containerd/Strict profile with Agent Sandbox installed and qualified
CNI enforcement; supply the immutable images and settings from the
[OpenShell operator guide](../../helm/ioc-enforcement-proxy/operator.md#experimental-native-openshell).
The [setup CLI](../../../cli/README.md) provides a separate generic Minikube
entry point with bundled resources; these Make commands operate on the checkout.

```sh
make minikube-image-refs KUBERNETES_VALUES=/absolute/path/installation.yaml
make minikube-run KUBERNETES_VALUES=/absolute/path/installation.yaml
make minikube-status
```

`images=local|pull` selects local builds or qualified published images.
`build=false` reuses local images. Image listing renders Helm without acquiring images
or applying resources. Unless `KUBERNETES_CF_ADDRESS` is supplied, it can query the
selected Minikube profile to resolve the host CF address. `run` prepares images, loads them,
installs the controller and waits for the release. Audit delivery uses the external CFN connection;
there are no proxy database, journal-server or BFF services to provision or forward.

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

The image helper does not enumerate or acquire the `OPENSHELL_*_IMAGE` runtime
references. Prepare those exact digests separately on the workload nodes, or ensure
the generated Pods can pull them. Its digest-loading path uses `minikube docker-env`
and requires a Docker-runtime profile; it cannot stage digests into OpenShell's
containerd profile. The application-specific NOA and Example MAS launchers have
their own containerd image staging.

The controller qualifies each physical Pod and uses protected binding grants.
Both the verifier and trusted SHADi sender hosts enforce generation leases;
old or held allows cannot authorize a replacement generation. Unsupported or
incomplete workload integration remains inactive with an explicit reason.

Generated adapters stay private to their adopted workloads. `uninstall` leaves
the namespace and controller installation state in place; `KUBERNETES_PURGE=true`
deletes the selected namespace, including its retained resources.

This profile uses development transport settings. Offline renderer/controller
and gate tests do not establish live Minikube qualification. Consult the
[adapter setup contract](../../../docs/specs/adapter-setup.md) for lifecycle,
revocation and acceptance requirements.
