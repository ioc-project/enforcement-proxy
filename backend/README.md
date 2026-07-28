# backend/

The core of the enforcement proxy: a CE-agnostic sidecar proxy plus its control
plane. This is where the allow/block decision, request logging, trace correlation,
and Kubernetes integration live.

> **Status:** structure only. This folder currently holds high-level READMEs that
> describe the intended layout mirrored from the legacy `ioc-proxy` project. No Go
> source or build manifests exist yet.

## Role

- **Data plane** — intercept in-scope MAS traffic and enforce a decision on it,
  either as an Envoy Go HTTP filter (`.so`) or as a standalone Go reverse proxy for
  local development.
- **Control plane** — a Kubernetes operator that discovers MAS application ports,
  injects the sidecar/EnvoyFilter, and serves an aggregator API for captured records.
- **Cognition Engine (CE) chain** — the policy extension point the proxy consults for
  allow/deny decisions, dialed over the `ioc.ce.v1` gRPC contract.
- **BFF** — a backend-for-frontend that adapts captured records/metrics/traces for the
  explorer UI.

## Enforcement invariant

The **L7 Envoy filter/proxy is the sole allow/block decision point** — a block returns
an Envoy local `403`. eBPF and Wasm are **correlation-only** and never make enforcement
decisions. See [`../.tome/wiki.md`](../.tome/wiki.md) and
[`../docs/decisions/`](../docs/decisions/).

## Internal layout

| Subdir | Role |
|--------|------|
| [`api/`](api/README.md) | Protobuf/gRPC + grpc-gateway (REST) contracts and generated stubs; REST client SDK. |
| [`cmd/`](cmd/README.md) | Binary entry points (standalone proxy, operator/aggregator, eBPF propagator, Envoy sidecar filter, debug sidecar). |
| [`internal/`](internal/README.md) | Private packages: CE chain, filter adapter, standalone data plane, operator controllers, BFF, domain/config/utils. |
| [`pkg/`](pkg/README.md) | Public/reusable packages: CE author API, `ioc.ce.v1` gRPC adapter, eBPF loader, shared infra. |
| [`bpf/`](bpf/README.md) | eBPF C sources for trace-context propagation and process discovery (read-only, correlation-only). |

## Tech direction (from legacy)

Go, gRPC + gRPC-Gateway (REST) via `buf`, PostgreSQL + GORM, Kubernetes
controller-runtime, Envoy `envoy.filters.http.golang`, eBPF (`bpf2go`).
