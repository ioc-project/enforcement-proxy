# Spec — Enforcement Rules

The initial release applies a **simple local allow/block rule** at the L7 Envoy
filter/proxy. Advanced policy (via the Cognition Engine) follows later.

## Behavior

- Evaluate each intercepted in-scope request against a simple local rule.
- On **allow**: forward to the upstream as normal.
- On **block**: stop the request synchronously and return an Envoy **local `403`** — the
  upstream call must not happen. The caller receives a clear denial.
- Record the outcome (and block reason) in the [request log](request-log.md).

## Decision point

The L7 Envoy filter/proxy is the **sole** allow/block decision point
([decision 0001](../decisions/0001-l7-envoy-sole-enforcement-point.md)). eBPF and Wasm do
not participate in the decision
([decision 0002](../decisions/0002-ebpf-and-wasm-are-correlation-only.md)).

## Evolution

Policy beyond the local rule is delegated to the Cognition Engine chain over the
`ioc.ce.v1` gRPC contract — see [`ce-grpc-contract.md`](ce-grpc-contract.md) and
[decision 0004](../decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md).
