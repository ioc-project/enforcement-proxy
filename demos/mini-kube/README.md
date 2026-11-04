# Minikube demos

The [NOA demo](noa/README.md) deploys its own native Helm application and platform
resources. The shared operator consumes protected canonical identity ConfigMaps
and generates Istio Envoy or native SHADi integration. Kubernetes setup does not
read Compose services, static gateway routes, host registries or credentials.
