# backend/bpf/

eBPF C sources (Beyla/OBI-derived) for trace-context propagation and process discovery.

> **Status:** structure only. Mirrored from legacy `ioc-proxy`; no source yet.
> In the legacy project this tree is **read-only** and compiled via `bpf2go`.

## Role

- Propagate W3C trace context and discover participating processes across MAS workloads to
  support end-to-end correlation.
- **The black-box trace-propagation path.** This is what makes an uninstrumented MAS observable to
  the fabric without a line of application code changing — a load-bearing component of the
  black-box operating model, not an optional extra
  ([ADR 0002](../../docs/decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md),
  [ADR 0008](../../docs/decisions/0008-white-box-and-black-box-operating-models.md)).
- **Applies no `Disposition`.** Propagation and enforcement are separate: a disposition comes from a
  Cognition Engine over the Enforcing CF APIs and is applied by the mediating component
  ([ADR 0001](../../docs/decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)).
- Traces land in **CF ingestion** over `ioc.cf.tracing.v1`, not in OXP
  ([ADR 0009](../../docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).
- Requires a recent Linux kernel and elevated privileges; see the security/deployment notes.
