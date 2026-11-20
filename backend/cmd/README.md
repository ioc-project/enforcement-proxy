<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# backend/cmd/

| Implemented entry point | Role |
|---|---|
| `ioc-shadi-verifier` | Private mTLS sender authorization and observations; shared core and direct CFN audit |
| `ioc-openshell-middleware` | Authenticated OpenShell middleware and direct CFN delivery (including middleware authorization and linked responses) |
| `ioc-node-guard` | Chained CNI, signed namespace receipts, private kernel helper and proxy supervisor |
| `ioc-proxy-entrypoint` | Baked-in validation/runtime dispatcher for the qualified native proxy derivative |
| `ioc-operator` | Docker/Kubernetes canonical identity reconciliation and generated Envoy, SHADi and native OpenShell setup |
| `ioc-sidecar-core` | Envoy Go shared library; configured HTTP mediation, CF submission, final CFN audit evidence |

`ioc-sidecar-core` is built with `-tags envoy -buildmode=c-shared` by `make sidecar-build`, not
started with `go run`. The local Compose runtime loads it into Envoy.

The trusted Rust sender host lives under `crates/`. ADR 0045 replaces the proxy-owned
supervisor with upstream OpenShell and the middleware adapter. `ioc-ebpf-propagator` is retired by ADR 0018 and is not a command to implement.
See [runtime guide](../../deployments/README.md).

See the [deployment guide](../../deployments/README.md) for native and Docker builds.

The sidecar command keeps its Envoy registration at the entry point. Activation, peer
observation and resource cleanup live in `ioc-sidecar-core/internal/host`; every test lives
under `ioc-sidecar-core/tests` or `ioc-sidecar-core/config/tests`, with fixtures in `tests/testdata`.
