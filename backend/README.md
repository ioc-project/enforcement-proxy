# backend/

The core of the enforcement proxy: a CE-agnostic sidecar proxy plus its control
plane. This is where mediation, applying the `Disposition`, request logging, trace
correlation, and Kubernetes integration live.

> **Status:** the initial implementation contains the AuditRecord domain/store/BFF and a minimal CF
> enforcement client service. The data-plane, tracing, eBPF and Kubernetes-controller descriptions below
> remain target architecture mirrored from `ioc-proxy`; they are not runnable in this branch.

The implemented runtime is `ioc-proxy-controller`, which owns PostgreSQL-backed AuditRecord reads
and internal gRPC journal appends.
That journal is mTLS by default: the controller verifies the sidecar workload
certificate and authorizes `AppendAuditRecord` by its configured URI SAN;
plaintext requires an explicit local-development setting at both endpoints.
`cfenforcement` and `core/enforcement` are reusable modules for a future mediating component to
connect to CF; neither is currently composed into a runtime process.

## Role

- **Data plane (target)** — **mediate** in-scope MAS traffic: buffer each L9 message or tool
  call, submit it to the Enforcing CF APIs, and **apply the returned `Disposition`**
  (`allow` / `block`; `modify` / `inject` deferred by
  [ADR 0013](../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)). Runs as an
  Envoy Go HTTP filter (`.so`) — the **Envoy filter adapter** — or
  as a standalone reverse proxy, the latter both for local development and, wrapped in
  a PID-1 process supervisor, as the **container-supervisor flavor**'s entrypoint. *Read "a standalone
  **Go** reverse proxy" until 2026-08-31: the supervisor's data-plane language was never decided, its
  observation prototype is Rust, and the runtime question is open on `-02j.3`.*
  **Settled 2026-09-07 — the data path is Rust, and it does not live in this directory.**
  [ADR 0028](../docs/decisions/0028-rust-is-the-data-plane-language.md) puts the mediation core and
  all three mediation adapters in **Rust**, and the AgentBridge specifically is a native Rust SLIM
  application ([ADR 0027](../docs/decisions/0027-the-agentbridge-runs-natively-in-rust.md)). What
  stays here under `backend/` is **Go**: the control plane and operator, the `ioc-proxy-controller`
  audit BFF, and ownership of the audit schema — with the mediation core journalling to it over an
  **RPC** rather than sharing a database driver
  ([ADR 0029](../docs/decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)). Two
  consequences to read plainly: the Envoy Go HTTP filter path named above is **superseded**, and no
  Rust Envoy host is established yet (`-8pu` stays open on that one question).

  Since [ADR 0021](../docs/decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)
  the **mediation adapter is the only per-flavor component**, so this core is shared by every flavor —
  the AgentBridge (**the default**, [ADR 0023](../docs/decisions/0023-the-agentbridge-is-the-default-flavor.md)),
  Envoy, the container supervisor, Cilium, eBPF and the interceptor SDK
  ([ADR 0007](../docs/decisions/0007-deployment-flavors.md)).
- **Control plane (target)** — a Kubernetes operator that discovers MAS application ports,
  injects the sidecar/EnvoyFilter, and serves an aggregator API for captured records.
- **Enforcement client (implemented)** — submits a reference-only request **to CF** over the
  `ioc.cf.enforcement.v1` gRPC contract (`Enforcement.GetDisposition`) and returns only `allow` or
  `block`. It does not mediate or apply traffic. There is no CE chain here: **CF** selects, invokes and aggregates the Cognition
  Engines ([ADR 0015](../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)),
  and the proxy holds no CE connection, registry or chain.
- **Trace emit (target)** — the `ioc.cf.tracing.v1` emitter that pushes a correlated `TraceItem`
  into CF ingestion, asynchronously, off the enforcement path.
- **BFF (implemented)** — AuditRecord queries over gRPC and grpc-gateway HTTP; HTTP remains
  read-only. The internal gRPC service also accepts final journal appends from the mediation path.

## Enforcement invariant

**The proxy applies; it does not judge.** Exactly one component applies exactly one
`Disposition` per mediated item, and that disposition comes from a Cognition Engine over
the Enforcing CF APIs — never from the proxy itself. `modify` and `inject` are
first-class outcomes of the **target** architecture alongside `allow` and `block`, but are **deferred
out of the initial delivery**, which targets `allow` and `block`
([ADR 0013](../docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)) — a build that
receives one it cannot apply must **fail explicitly**, never downgrade. On HTTP paths a `block` is
enacted as an Envoy local `403`; on SLIM, the transport-native forms in
[`../docs/specs/slim-mediation.md`](../docs/specs/slim-mediation.md).

The **Envoy filters and the Wasm injector** carry **black-box trace propagation into CF ingestion**.
They do not apply a disposition. *Corrected 2026-09-04: this sentence began "eBPF, the Envoy filters,
and the Wasm injector carry…". Since
[ADR 0018](../docs/decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) the proxy ships
**no privileged eBPF loader** and only consumes eBPF signal others produce, so propagation is carried
by Envoy + Wasm **alone**. And since
[ADR 0024](../docs/decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) the
whole tracing workstream is unscheduled — December carries the Enforcement contract only, with the
audit record as its sole evidence surface.* See
[ADR 0001](../docs/decisions/0001-mediation-and-disposition-at-the-mas-boundary.md),
[ADR 0009](../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md),
and [`../docs/specs/enforcement-rules.md`](../docs/specs/enforcement-rules.md).

The proxy has **two outbound contracts and no fabric read path** — see
[`../docs/architecture.md`](../docs/architecture.md).

## Internal layout

| Subdir | Role |
|--------|------|
| [`api/`](api/README.md) | Protobuf/gRPC + grpc-gateway (REST) contracts and generated stubs; REST client SDK. |
| [`cmd/`](cmd/README.md) | Implemented audit BFF; proxy/sidecar commands remain target architecture. |
| [`internal/`](internal/README.md) | Implemented audit/BFF/enforcement modules; filter, standalone data plane and Kubernetes controllers remain target architecture. |
| [`pkg/`](pkg/README.md) | Public/reusable packages: the `ioc.cf.enforcement.v1` gRPC client (consumed from CF's pinned `ioc-scale-cfn-svc` module, not defined here) and shared infra. *No eBPF loader — the proxy ships none (ADR 0018).* |
| [`bpf/`](bpf/README.md) | eBPF C sources, **structure only and superseded** — the proxy loads no eBPF (ADR 0018) and propagation is Envoy + Wasm. Applies no disposition, and has **no mediation adapter**. |

## Tech direction (from legacy)

Go, gRPC + gRPC-Gateway (REST) via `buf`, PostgreSQL + GORM, Kubernetes
controller-runtime, Envoy `envoy.filters.http.golang`, eBPF (`bpf2go`).
