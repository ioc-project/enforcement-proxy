# Specs

Specifications for the initial behavior of the enforcement proxy. These stay high-level and
describe **what** the proxy must do; byte-level contracts and implementation detail arrive
with the code.

## Index

| Spec | Scope |
|------|-------|
| [`traffic-paths.md`](traffic-paths.md) | What the proxy mediates — L9 conversations and tool calling — the in-scope HTTP paths, and delegated vs. transparent interception. |
| [`slim-mediation.md`](slim-mediation.md) | The same two interaction classes carried over **SLIM**, through the **AgentBridge** — endpoint termination rather than interception, the SLIMRPC and group topologies, the transport-native form of each `Disposition`, and the optional **containment layer** beside it ([decision 0022](../decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). |
| [`enforcement-rules.md`](enforcement-rules.md) | The mediate → submit → `Disposition` → apply loop, and the semantics of `allow` / `block` (the initial delivery) plus `modify` / `inject` (target, deferred by [ADR 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md)). |
| [`request-log.md`](request-log.md) | The structured, auditable record produced for every mediated item, including the submitted and applied forms. |
| [`enforcement-contract.md`](enforcement-contract.md) | **The Enforcement contract** — the three Cognition Fabric API tiers and the `ioc.cf.enforcement.v1` contract beneath the Enforcing tier. |
| [`tracing-contract.md`](tracing-contract.md) | **The Tracing contract** — the emit-only `ioc.cf.tracing.v1` path by which correlated traces reach CF ingestion. |

## The two contracts

The proxy has exactly two outbound obligations to the fabric, and every deployment flavor implements
both: **Enforcement** (`ioc.cf.enforcement.v1` — request/response, the proxy waits for a `Disposition`) and
**Tracing** (`ioc.cf.tracing.v1` — emit-only, correlated traces into CF ingestion). Both go to CF;
neither goes to OXP. See [decision 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).

## Naming convention for contract namespaces

Settled 2026-08-28 (`ioc-scaling-enforcement-proxy-1qk`), codifying the shape
[decision 0014](../decisions/0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md)
established when it named the Enforcement contract for CF.

**`ioc.<peer>.<surface>.v<N>`**

| Segment | Meaning |
|---|---|
| `ioc` | The portfolio |
| `<peer>` | The **party the proxy calls** — `cf` for the Cognition Fabric. Not the domain, not the capability |
| `<surface>` | One contract, one job — `enforcement`, `tracing` |
| `v<N>` | **Versioned per surface, not per peer.** `ioc.cf.tracing.v2` may exist while `ioc.cf.enforcement.v1` is still current |

Two rules follow, and both are the point of writing this down:

- **`ioc.cf.v1` is not available.** 0014 rejected it because a single fabric-wide version claims the
  whole CF `v1` namespace for one of what are now two contracts, and would force the surfaces to
  version in lockstep. A third CF surface takes a third `<surface>` segment and its own version line.
- **The proxy's own package is deliberately outside `ioc.cf.*`.** `ioc/proxy/v1alpha1` carries the
  proxy's *inbound* admin and propagator API. It is **not a fabric contract** — nobody in the fabric
  calls it — so it takes no `<peer>` segment and is not governed by the rule above.

See also the tracked [decisions](../decisions/README.md) for the rationale behind these.
