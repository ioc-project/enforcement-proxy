# backend/cmd/

| Implemented entry point | Role |
|---|---|
| `ioc-proxy-controller` | PostgreSQL schema owner, gRPC audit append/read, read-only HTTP gateway |
| `ioc-agentbridge` | One-shot A2A/SLIM relay; separate native module, shared CF mediation and journal |
| `ioc-sidecar-core` | Envoy Go shared library; configured HTTP mediation, CF submission, final journal evidence |

`ioc-sidecar-core` is built with `-tags envoy -buildmode=c-shared` by `make sidecar-build`, not
started with `go run`. The local Compose runtime loads it into Envoy.

AgentBridge demo migration remains separate. Supervisor and operator commands remain
targets. `ioc-ebpf-propagator` is retired by ADR 0018 and is not a command to implement.
See [runtime guide](../../deployments/README.md).

See the [AgentBridge runtime guide](../../docs/runtime/agentbridge.md) for native and Docker builds.
