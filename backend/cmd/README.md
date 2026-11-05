# backend/cmd/

| Implemented entry point | Role |
|---|---|
| `ioc-mediation-core` | Audit-destination settings, internal debug PostgreSQL, gRPC audit append/read and read-only HTTP gateway; CF-owned audit forwarding with committed receipts |
| `ioc-shadi-verifier` | Private mTLS sender authorization and observations; shared CF core and journal |
| `ioc-operator` | Scoped CASA workload adoption, protected profiles and Istio composition/qualification |
| `ioc-sidecar-core` | Envoy Go shared library; configured HTTP mediation, CF submission, final journal evidence |

`ioc-sidecar-core` is built with `-tags envoy -buildmode=c-shared` by `make sidecar-build`, not
started with `go run`. The local Compose runtime loads it into Envoy.

The trusted Rust sender host lives under `crates/`. The supervisor command remains a
target. `ioc-ebpf-propagator` is retired by ADR 0018 and is not a command to implement.
See [runtime guide](../../deployments/README.md).

See the [deployment guide](../../deployments/README.md) for native and Docker builds.
