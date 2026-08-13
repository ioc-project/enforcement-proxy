# Specs

Specifications for the initial behavior of the enforcement proxy. These stay high-level and
describe **what** the proxy must do; byte-level contracts and implementation detail arrive
with the code.

## Index

| Spec | Scope |
|------|-------|
| [`traffic-paths.md`](traffic-paths.md) | What the proxy mediates — L9 conversations and tool calling — the in-scope HTTP paths, and delegated vs. transparent interception. |
| [`slim-mediation.md`](slim-mediation.md) | The same two interaction classes carried over **SLIM** — endpoint termination rather than interception, the SLIMRPC and group topologies, and the transport-native form of each `Disposition`. |
| [`enforcement-rules.md`](enforcement-rules.md) | The mediate → submit → `Disposition` → apply loop, and the semantics of `allow` / `block` (the initial delivery) plus `modify` / `inject` (target, deferred by [ADR 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md)). |
| [`request-log.md`](request-log.md) | The structured, auditable record produced for every mediated item, including the submitted and applied forms. |
| [`enforcement-contract.md`](enforcement-contract.md) | **The Enforcement contract** — the three Cognition Fabric API tiers and the `ioc.cf.enforcement.v1` contract beneath the Enforcing tier. |
| [`tracing-contract.md`](tracing-contract.md) | **The Tracing contract** — the emit-only `ioc.cf.tracing.v1` path by which correlated traces reach CF ingestion. |

## The two contracts

The proxy has exactly two outbound obligations to the fabric, and every deployment flavor implements
both: **Enforcement** (`ioc.cf.enforcement.v1` — request/response, the proxy waits for a `Disposition`) and
**Tracing** (`ioc.cf.tracing.v1` — emit-only, correlated traces into CF ingestion). Both go to CF;
neither goes to OXP. See [decision 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).

See also the tracked [decisions](../decisions/README.md) for the rationale behind these.
