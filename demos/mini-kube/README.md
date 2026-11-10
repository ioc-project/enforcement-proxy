# Minikube demos

The [NOA demo](noa/README.md) deploys its own native Helm application and platform
resources. The shared operator consumes protected canonical identity ConfigMaps
and generates Istio Envoy or native SHADi integration. Kubernetes setup does not
read Compose services, static gateway routes, host registries or credentials.

The independent [Example MAS developer guide](example-mas/README.md) runs a small
coordinator/worker/MCP application with genuine Observe SDK, complete CFN/OXP and
the published demo-ce. It owns its Minikube setup and uses the same canonical
identity artifact for native Envoy or SHADi.
