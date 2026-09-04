# backend/bpf/

eBPF C sources (Beyla/OBI-derived) for trace-context propagation and process discovery.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.
> In the legacy project this tree is **read-only** and compiled via `bpf2go`.

> ### ⚠️ This directory describes a component the project decided not to ship
>
> **Corrected 2026-09-04.** Since
> [ADR 0018](../../docs/decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)
> (2026-08-28) the proxy is a **passive consumer of eBPF signal**: it ships **no privileged eBPF
> loader**, requests no `CAP_BPF`, ships no privileged DaemonSet, and carries **no kernel-version
> support matrix**. It reads eBPF-derived signal that a cluster's own tooling already produces, to
> enrich process discovery — nothing more. Two consequences for this tree:
>
> - **Propagation is not ours.** Writing trace context into traffic that does not carry it needs a
>   loaded program, and there is no passive form of it. Black-box propagation is carried by the
>   **Envoy filter and the Wasm injector alone**.
> - **Nothing here is scheduled.** ADR 0018 removed the eBPF trace path from December, and
>   [ADR 0024](../../docs/decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)
>   (2026-08-31) removed the whole tracing workstream from it. `-15c.1` is undated passive
>   *consumption*.
>
> Treat the Role list below as the **superseded** intent, kept per *retire, don't delete*.

## Role *(superseded — read against the notice above)*

- Propagate W3C trace context and discover participating processes across MAS workloads to
  support end-to-end correlation. **The proxy does not do the propagating** (ADR 0018).
- ~~**The black-box trace-propagation path.**~~ **Retired.** This read *"a load-bearing component of
  the black-box operating model, not an optional extra"*
  ([ADR 0002](../../docs/decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md),
  [ADR 0008](../../docs/decisions/0008-white-box-and-black-box-operating-models.md)). eBPF is
  **additive, never required**, and never a precondition for mediation to start or continue — on the
  sidecar flavor the Envoy Go HTTP filter plus the Wasm injector already satisfy mediation *and*
  black-box propagation on their own.
- **Applies no `Disposition`.** Propagation and enforcement are separate: a disposition comes from a
  Cognition Engine over the Enforcing CF APIs and is applied by the mediating component
  ([ADR 0001](../../docs/decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)). This is
  also why **eBPF has no mediation adapter** — there is no analogue of Envoy's local `403` for a bare
  eBPF program, so there is nothing for an adapter to express.
- Traces land in **CF ingestion** over `ioc.cf.tracing.v1`, not in OXP
  ([ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)) —
  **when tracing is scheduled**, which it is not (ADR 0024).
- ~~Requires a recent Linux kernel and elevated privileges.~~ **Retired** — the proxy asks for neither.
  That requirement was the strongest argument against shipping a loader at all, and ADR 0018 accepted
  it: privilege is the hardest thing to get approved into a deployment, and a loader buys correlation
  depth, never enforcement power.
