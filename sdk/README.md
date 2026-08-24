# sdk/

Two things live here: the **interceptor SDK** — a first-class mediation data path — and the
generated client stubs for the proxy and Cognition Fabric contracts.

> **Status:** the interceptor implementation remains structure only, but generated Python gRPC
> stubs for `ioc.cf.tracing.v1` are versioned here.

## Role

### The interceptor SDK — the fifth deployment flavor

An in-process data path that **replaces the sidecar, Envoy filter, and eBPF entirely**: it
intercepts the workload's outbound calls, submits each mediated L9 message or tool call over
`ioc.cf.enforcement.v1`, applies the returned `Disposition`, and emits the correlated trace over
`ioc.cf.tracing.v1`. Same mediation, same disposition semantics, same two contracts as every cluster
flavor — in-process, with no Kubernetes
([ADR 0007](../docs/decisions/0007-deployment-flavors.md)).

It is the project's **adoption accelerator**: it reduces a first encounter with enforcement from a
cluster build to an import, which is why it is a supported data path rather than a demo artifact, and
how design partners and demos will meet the proxy first.

Its limits are stated plainly rather than hidden:

- **Cooperative, not gray-box.** It requires the workload to adopt it, so it cannot serve the
  black-box MAS IoC targets. That is what the cluster flavors are for — and, where there is no
  cluster, the **container supervisor**, which gets the same no-Kubernetes reach for an image change
  instead of a code change ([ADR 0007](../docs/decisions/0007-deployment-flavors.md)).
- **One implementation per language.** Python first; a second language is a deliberate investment
  decision. Its standing as tooling versus product is tracked by
  `ioc-scaling-enforcement-proxy-p6g`.
- **Distinct from the white-box OpenTelemetry SDK.** That one is instrumentation for observability;
  this one is a mediation data path. A workload may use either, both, or neither
  ([ADR 0008](../docs/decisions/0008-white-box-and-black-box-operating-models.md)).

### Generated client stubs

- Typed clients for the proxy/propagator and for both fabric contracts — `ioc.cf.enforcement.v1` (the
  Enforcement contract the proxy calls CF with) and `ioc.cf.tracing.v1` (the emit-only Tracing contract) —
  without depending on the proxy's build.
- Language stubs are **generated** from `backend/api`; treat generated code as do-not-edit. The
  current generated output is the Go/Python client surface for `ioc.cf.tracing.v1`; the proxy's own
  Explorer client follows when its admin API is specified.

## Tech direction (from legacy)

Python gRPC stubs initially; additional languages follow the same generate-from-proto
model.
