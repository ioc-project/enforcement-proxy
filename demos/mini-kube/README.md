# Minikube demos

The [NOA demo](noa/README.md) uses the same public commands, configuration and
onboarding as Compose, with `infra=mini-kube` and either `adapter=envoy` or `adapter=shadi`.
Envoy preserves operator A2A adoption and adds the MCP/LLM gateway; SHADi reuses its
trusted sender hosts and native demo runtime. See the linked validation guide for
actual qualification and limits.
