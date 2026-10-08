# backend/cmd/

| Implemented entry point | Role |
|---|---|
| `ioc-proxy-controller` | PostgreSQL schema owner, gRPC audit append/read, read-only HTTP gateway |
| `ioc-shadi-verifier` | Private mTLS sender authorization and observations; shared CF core and journal |
| `ioc-sidecar-core` | Envoy Go shared library; configured HTTP mediation, CF submission, final journal evidence |

`ioc-sidecar-core` is built with `-tags envoy -buildmode=c-shared` by `make sidecar-build`, not
started with `go run`. The local Compose runtime loads it into Envoy.

The trusted Rust sender host lives under `crates/`. Supervisor and operator commands remain
targets. `ioc-ebpf-propagator` is retired by ADR 0018 and is not a command to implement.
See [runtime guide](../../deployments/README.md).

See the [deployment guide](../../deployments/README.md) for native and Docker builds.
