<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Minikube demos

These application-specific `make demo` launchers own their native workloads and
qualification. They have not migrated to the generic
[setup CLI](../../cli/README.md), which accepts user-supplied Kubernetes workloads
and values rather than built-in demo profiles.

The [NOA demo](noa/README.md) deploys its own native Helm application and platform
resources. The shared operator consumes protected canonical identity ConfigMaps
and generates Istio Envoy, native SHADi or OpenShell integration. Kubernetes setup does not
read Compose services, static gateway routes, host registries or credentials.

The independent [Example MAS developer guide](example-mas/README.md) runs a small
coordinator/worker/MCP application with genuine Observe SDK, complete CFN/OXP and
the published demo-ce. It owns its Minikube setup and uses the same canonical
identity artifact for native Envoy, SHADi or OpenShell.

Use `make demo name=noa adapter=openshell infra=mini-kube` for the public native
OpenShell lifecycle. It requires a compatible containerd profile, Strict supplementary
group support and enforced Calico policies. The full six-role owner identity artifact
selects five native sandboxes; the `noa` caller provides routing-only ingress.
The [NOA guide](noa/README.md) documents lifecycle actions, independent model
receipts and explicit outage opt-in. The [validation record](noa/docs/validation.md)
separates the earlier generic backend campaign from public launcher evidence.
