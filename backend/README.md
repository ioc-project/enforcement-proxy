# backend/

The core of the enforcement proxy: a CE-agnostic sidecar proxy plus its control
plane. This is where mediation, applying the `Disposition`, request logging, trace
correlation, and Kubernetes integration live.

> **Status:** enforcement foundation. The Go module contains the CF client, audit store,
> BFF and a configured HTTP harness. L9/tool-call classification, tracing emit and the
> remaining deployment flavors are intentionally pending their specifications.

## Role

- **Data plane** — **mediate** in-scope MAS traffic: buffer each L9 message or tool
  call, submit it to the Enforcing CF APIs, and **apply the returned `Disposition`**
  (`allow` / `block`; `modify` / `inject` deferred by
  [ADR 0013](../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)). Runs as an
  Envoy Go HTTP filter (`.so`) or
  as a standalone Go reverse proxy — currently an explicitly configured HTTP development harness,
  not a claim that arbitrary HTTP is L9/tool traffic — and, wrapped in
  a PID-1 process supervisor, as the **container-supervisor flavor**'s entrypoint. Shares one
  mediation abstraction with the eBPF, Cilium, container-supervisor, and interceptor-SDK flavors
  ([ADR 0007](../docs/decisions/0007-deployment-flavors.md)).
- **Control plane** — a Kubernetes operator that discovers MAS application ports,
  injects the sidecar/EnvoyFilter, and serves an aggregator API for captured records.
- **Enforcement client** — submits each mediated item **to CF** over the
  `ioc.cf.enforcement.v1` gRPC contract (`Enforcement.GetDisposition`) and applies the returned
  `Disposition`. There is no CE chain here: **CF** selects, invokes and aggregates the Cognition
  Engines ([ADR 0015](../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)),
  and the proxy holds no CE connection, registry or chain.
- **Trace emit (target, not in this foundation)** — a future `ioc.cf.tracing.v1` emitter will
  push correlated `TraceItem`s into CF ingestion asynchronously, off the enforcement path.
- **BFF** — a backend-for-frontend that adapts captured records/metrics/traces for the
  explorer UI.

## Enforcement invariant

**The proxy applies; it does not judge.** Exactly one component applies exactly one
`Disposition` per mediated item, and that disposition comes from a Cognition Engine over
the Enforcing CF APIs — never from the proxy itself. `modify` and `inject` are
first-class outcomes alongside `allow` and `block`; on HTTP paths a `block` is enacted as
an Envoy local `403`.

eBPF, the Envoy filters, and the Wasm injector carry **black-box trace propagation into
CF ingestion**. They do not apply a disposition. See
[ADR 0001](../docs/decisions/0001-mediation-and-disposition-at-the-mas-boundary.md),
[ADR 0009](../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md),
and [`../docs/specs/enforcement-rules.md`](../docs/specs/enforcement-rules.md).

The proxy has **two outbound contracts and no fabric read path** — see
[`../docs/architecture.md`](../docs/architecture.md).

## Internal layout

| Subdir | Role |
|--------|------|
| [`api/`](api/README.md) | Protobuf/gRPC + grpc-gateway (REST) contracts and generated stubs; REST client SDK. |
| [`cmd/`](cmd/README.md) | Binary entry points (standalone proxy, operator/aggregator, eBPF propagator, Envoy sidecar filter, debug sidecar). |
| [`internal/`](internal/README.md) | Private packages: CE chain, filter adapter, standalone data plane, operator controllers, BFF, domain/config/utils. |
| [`pkg/`](pkg/README.md) | Public/reusable packages: the `ioc.cf.enforcement.v1` gRPC client, eBPF loader, shared infra. |
| [`bpf/`](bpf/README.md) | eBPF C sources for trace-context propagation and process discovery — the black-box trace path (read-only tree; applies no disposition). |

## Tech direction (from legacy)

Go, gRPC + gRPC-Gateway (REST) via `buf`, PostgreSQL + GORM, Kubernetes
controller-runtime, Envoy `envoy.filters.http.golang`, eBPF (`bpf2go`).
