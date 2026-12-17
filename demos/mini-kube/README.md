<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Minikube demos

Follow [single-file onboarding](../README.md#single-file-onboarding) to install
the editable launcher. After preparing the selected demo's prerequisites, run
`ioc-proxy-cli up -f demos/mini-kube/noa/ioc.yaml` or
`ioc-proxy-cli up -f demos/mini-kube/example-mas/ioc.yaml`.

The launchers prepare native workloads and qualification inputs,
then use the installed [setup CLI](../../cli/README.md) for platform operations,
registration, workspace/CE association and proxy enrollment/retirement. The CLI
accepts native inputs rather than built-in demo profiles. Docker and Minikube
share each application's sources in [`../applications/`](../applications/README.md).
Before enrollment, the CLI checks a rendered application snapshot and stops on
known compatibility blockers; runtime trust and live qualification remain separate.

The [NOA demo](noa/README.md) deploys its own native Helm application and platform
resources. The shared operator consumes protected canonical identity ConfigMaps
and generates Istio Envoy or OpenShell integration. Kubernetes setup does not
read Compose services, static gateway routes, host registries or credentials.

The independent [Example MAS developer guide](example-mas/README.md) runs a small
coordinator/worker/MCP application with genuine Observe SDK, complete CFN/OXP and
the published demo-ce. It owns its Minikube setup and uses the same canonical
identity artifact for native Envoy or OpenShell. Both application launchers create
containerd profiles for either adapter, with Docker as the Minikube driver.
Existing Docker-runtime profiles are preserved and refused; select a separate
profile rather than converting one in place.

Use `ioc-proxy-cli up -f demos/mini-kube/noa/ioc.yaml` for the public native
OpenShell lifecycle. It requires a compatible containerd profile, Strict supplementary
group support and enforced Calico policies. The full six-role owner identity artifact
selects five native sandboxes; the `noa` caller provides routing-only ingress.
The [NOA guide](noa/README.md) documents lifecycle actions, independent model
receipts and explicit outage opt-in. The [validation record](noa/docs/validation.md)
separates the earlier generic backend campaign from public launcher evidence.

## Istio charts for Envoy

Both demos use Istio 1.30.2. Helm normally fetches the pinned OCI charts from
`gcr.io/istio-release`. If that registry is unavailable, download the matching
[official release archive](https://github.com/istio/istio/releases/tag/1.30.2)
for your platform. Verify its SHA-256 against the published checksum and extract
it locally. Before `app cluster-up` and `up`, set this in the same terminal:

```sh
export DEMO_ISTIO_CHARTS=/absolute/path/to/istio-1.30.2/manifests/charts
```

This selects the trusted local base, istiod and CNI charts and the matching
`docker.io/istio` images. Each chart name, version and application version must
match the pinned release. No download fallback happens automatically.
Unset the variable to resume using the OCI registry.

## Envoy node guard prerequisites

Use a dedicated profile and kubeconfig. Start the profile with
`ioc-proxy-cli app cluster-up -f <demo-ioc.yaml>`. The cluster administrator
provisions the node guard signing Secret separately, before `up`. Follow the
[NOA instructions](noa/README.md) or [Example MAS instructions](example-mas/README.md)
for the operator namespace, Secret, public key, CNI conflist and DNS addresses.

Compare both IP families on the selected node and in the exact guard image.
Set `PROFILE` to the demo profile and `NODE_GUARD_IMAGE` to its locally available
guard image reference.

```sh
minikube -p "$PROFILE" ssh -- '/usr/sbin/iptables --version && /usr/sbin/ip6tables --version'
docker run --rm --pull=never --network=none --read-only --cap-drop=ALL \
  --security-opt=no-new-privileges --entrypoint=/bin/sh "$NODE_GUARD_IMAGE" \
  -ec '/usr/sbin/iptables --version && /usr/sbin/ip6tables --version'
```

Each pair must report the same backend (`legacy` or `nf_tables`). If they differ,
prepare a compatible dedicated node or select a matching guard image before
enrollment. The CLI stops on a mismatch and leaves the node's backend unchanged.

## Local image registry

Both charts stage images in a single-node development registry on node port 5000.
It requests 128Mi of memory, has a 512Mi limit, and stores blobs in a 20Gi
`demo-registry` PVC using the default StorageClass. The `Recreate` deployment
strategy stops the previous registry Pod before an upgrade starts its replacement;
image imports and pulls are unavailable during that brief restart.

Chart values `registry.resources` and `registry.persistence` accept Kubernetes
resource requirements and a PVC spec respectively. The demo launchers use the
checked-in chart defaults; a one-off Helm override is not retained by later demo
launcher upgrades. The PVC has `helm.sh/resource-policy: keep`, like the platform
database claims: Pod replacement and Helm uninstall retain blobs. Deleting the
Minikube profile still deletes its local storage. This is not a production registry.

### Upgrading an existing ephemeral registry

Upgrade the existing full release **before** the next image import. The launchers
deliberately do not replace an existing full release with a registry-only release.
From the repository root, select the demo, its existing context and adapter:

```sh
demo=noa                         # or example-mas
context=ioc-istio-qualification  # the existing profile, not a new one
proxy.adapter: envoy                    # the currently deployed adapter
export NOA_K8S_PROFILE="$context" EXAMPLE_K8S_PROFILE="$context"
ioc-proxy-cli down -f demos/mini-kube/"$demo"/ioc.yaml
helm upgrade "$demo-demo" "demos/mini-kube/$demo/helm" \
  --kube-context "$context" --namespace "ioc-$demo-demo" \
  --reset-then-reuse-values
kubectl --context "$context" -n "ioc-$demo-operator" \
  rollout status deployment/demo-registry --timeout=180s
DEMO_BUILD=false ioc-proxy-cli up -f demos/mini-kube/"$demo"/ioc.yaml
```

Use the same profile environment and identity selection as the existing demo.
With Helm 4, add `--server-side=false` to match the launcher's update strategy.
`--reset-then-reuse-values` retains existing release inputs while adding the new
chart defaults; do not combine it with `--reuse-values` or `--reset-values`.
Existing container-local blobs are not migrated to the PVC. The final `up` reloads
them before restarting applications; `DEMO_BUILD=false` requires the existing local
images, otherwise omit it to rebuild. No CF/SCOPE data or identities are deleted.

To reclaim registry storage after retiring the demo and uninstalling its Helm
release, explicitly delete only `pvc/demo-registry` in that demo's operator
namespace. A later installation must import its images again.
