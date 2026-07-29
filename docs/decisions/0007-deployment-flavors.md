# 0007 — Four deployment flavors, one `Disposition` contract

**Status:** Accepted

## Context

Mediation has to happen somewhere in the path of an L9 interaction, and there is no single place
that suits every adopter. **Most production MAS deployments run on Kubernetes**, which argues for a
sidecar. But some clusters refuse sidecar injection, some are standardized on Cilium's eBPF data
plane, and a developer trying enforcement for the first time on a laptop or in a notebook has no
cluster at all.

The temptation is to pick one mechanism and call the others out of scope. The problem with that is
adoption: if the only way to see enforcement work is to stand up Kubernetes, Istio, and an operator,
most people never see it work. Meanwhile the mediation *semantics* — submit an item, get a
`Disposition`, apply it — are identical regardless of how the component got into the path.

## Decision

Ship **four deployment flavors**, all implementing the **same submit/`Disposition` contract**
([0001](0001-mediation-and-disposition-at-the-mas-boundary.md)):

| Flavor | Mediation mechanism | Trace propagation | Primary use |
|---|---|---|---|
| **Sidecar + Envoy filter** *(default)* | Injected per-workload sidecar running an Envoy HTTP filter | Envoy filter preserves/creates/forwards `traceparent` | **Kubernetes — the primary production target** |
| **eBPF** | Host-level interception and process discovery | eBPF propagates W3C trace context | Kubernetes clusters where sidecar injection is unwanted |
| **Cilium** | Cilium's eBPF data plane as the interception point | Cilium-native flow visibility into OXP | Clusters standardized on Cilium |
| **Interceptor SDK** | In-process interception of outbound calls | In-process `traceparent` propagation | **Development and testing**; demos, notebooks, design-partner trials |

Three consequences of "one contract" are load-bearing and deliberate:

1. **Kubernetes is the primary target.** The sidecar + Envoy flavor is the default and the one the
   roadmap treats as production.
2. **Cilium is a first-class flavor, not a variant of the eBPF path.** It trades a per-workload
   sidecar for enforcement as a property of the cluster data plane, and it gets a dedicated epic.
   Whether it can mediate L7 L9 messages or only propagate traces is open
   ([`../discussions.md`](../discussions.md) #8).
3. **The interceptor SDK replaces the sidecar, Envoy filter, and eBPF entirely** for development
   and testing, and is positioned as the project's **adoption accelerator**. It reduces a first
   encounter with enforcement from a cluster build to an import, which is why it is a supported
   data path rather than a demo artifact.

The SDK's limitation is stated plainly rather than hidden: it requires the workload to adopt it, so
it is **cooperative, not gray-box**, and it costs one implementation per language. It therefore
cannot replace the Kubernetes flavors for the gray-box MAS that IoC targets.

## Consequences

- **The `Disposition` contract must be specified before any flavor is built.** It is implemented
  four times; a late specification means fourfold rework. This raises the contract from "a task
  under an epic" to the roadmap's highest-leverage item ([`../issues.md`](../issues.md) I1).
- **A shared mediation abstraction is needed early**, or the Envoy-filter and Cilium paths will
  grow two copies of the same submit-and-apply logic ([`../issues.md`](../issues.md) I5). Cheapest
  to draw before either exists.
- **Cilium and the interceptor SDK each get a dedicated P1 epic.** The SDK epic supersedes
  hackathon epic `ioc-scaling-enforcement-proxy-j3c` and discussion
  `ioc-scaling-enforcement-proxy-fse`, which explored the idea.
- Per-language SDK cost is real and recurring. Python first; a second language is a deliberate
  investment decision, not a given.
- `deployments/` carries Helm charts and manifests for the cluster flavors including Cilium;
  `sdk/` carries the interceptor SDKs.
- The SDK's standing as tooling versus product is an open disagreement, recorded as D1 in
  [`../issues.md`](../issues.md); this ADR settles only its status as a supported data path.
