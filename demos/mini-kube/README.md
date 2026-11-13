# Minikube demos

The [NOA demo](noa/README.md) deploys its own native Helm application and platform
resources. The shared operator consumes protected canonical identity ConfigMaps
and generates Istio Envoy, native SHADi or OpenShell integration. Kubernetes setup does not
read Compose services, static gateway routes, host registries or credentials.

Use `make demo name=noa adapter=openshell infra=mini-kube` for the public native
OpenShell lifecycle. It requires a compatible containerd profile, Strict supplementary
group support and enforced Calico policies. The full six-role owner identity artifact
selects five native sandboxes; the `noa` caller provides routing-only ingress.
The [NOA guide](noa/README.md) documents lifecycle actions, independent model
receipts and explicit outage opt-in. The [validation record](noa/docs/validation.md)
separates the earlier generic backend campaign from public launcher evidence.
