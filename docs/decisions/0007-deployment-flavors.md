# 0007 — Five deployment flavors, one `Disposition` contract

**Status:** Accepted — *four flavors when first accepted; the container-supervisor flavor was added
and this ADR rewritten in place on 2026-07-30.*

## Context

Mediation has to happen somewhere in the path of an L9 interaction, and there is no single place
that suits every adopter. **Most production MAS deployments run on Kubernetes**, which argues for a
sidecar. But some clusters refuse sidecar injection, some are standardized on Cilium's eBPF data
plane, and a developer trying enforcement for the first time on a laptop or in a notebook has no
cluster at all.

There is also a real deployment shape between those two poles: a MAS whose components are **packaged
as Docker containers but run without Kubernetes** — docker-compose on a single host, an edge or
air-gapped box, a design partner's evaluation environment. The sidecar flavor cannot reach it,
because there is no injection webhook and no pod to inject into. The interceptor SDK can, but only by
asking the agent's authors to import a library — and in these environments the adopter frequently
**controls the image without owning the code**: they can rebuild or rebase, but they cannot patch the
agent.

The temptation is to pick one mechanism and call the others out of scope. The problem with that is
adoption: if the only way to see enforcement work is to stand up Kubernetes, Istio, and an operator,
most people never see it work. Meanwhile the mediation *semantics* — submit an item, get a
`Disposition`, apply it — are identical regardless of how the component got into the path.

## Decision

Ship **five deployment flavors**, all implementing the **same submit/`Disposition` contract**
([0001](0001-mediation-and-disposition-at-the-mas-boundary.md)):

| Flavor | Mediation mechanism | Trace propagation | Primary use |
|---|---|---|---|
| **Sidecar + Envoy filter** *(default)* | Injected per-workload sidecar running an Envoy HTTP filter | Envoy filter preserves/creates/forwards `traceparent` | **Kubernetes — the primary production target** |
| **eBPF** | Host-level interception and process discovery | eBPF propagates W3C trace context | Kubernetes clusters where sidecar injection is unwanted |
| **Cilium** | Cilium's eBPF data plane as the interception point | Cilium-native flow visibility into CF ingestion | Clusters standardized on Cilium |
| **Container supervisor** | A supervisor process running as PID 1 **inside the agent's container**, which spawns and owns the agent process and mediates its traffic | Supervisor creates/forwards `traceparent` at the container boundary, as Envoy does | **Containerized MAS without Kubernetes** — compose, single host, edge, design-partner trials |
| **Interceptor SDK** | In-process interception of outbound calls | In-process `traceparent` propagation | **Development and testing**; demos, notebooks |

Four consequences of "one contract" are load-bearing and deliberate:

1. **Kubernetes is the primary target.** The sidecar + Envoy flavor is the default and the one the
   roadmap treats as production.
2. **Cilium is a first-class flavor, not a variant of the eBPF path.** It trades a per-workload
   sidecar for enforcement as a property of the cluster data plane, and it gets a dedicated epic.
   Whether it can mediate L7 L9 messages or only propagate traces is open
   (`ioc-scaling-enforcement-proxy-gxf`).
3. **The container supervisor is the no-Kubernetes production path**, not a demo convenience. It
   costs an **image change instead of a code change** — the agent image's entrypoint becomes the
   supervisor, with the original command as its child — which places it at a genuinely distinct point
   in the adoption space: **no application source is touched, so it stays black-box toward the
   workload, but it does require control of the image.** Compared to a sibling proxy container it is
   the stronger position, because owning PID 1 means owning the child's environment, its lifetime, and
   its network namespace, which is what makes non-bypass enforceable rather than merely configured.
4. **The interceptor SDK replaces the sidecar, Envoy filter, and eBPF entirely** for development and
   testing, and is positioned as the project's **adoption accelerator**. It reduces a first encounter
   with enforcement from a cluster build to an import, which is why it is a supported data path rather
   than a demo artifact.

Two limitations are stated plainly rather than hidden:

- The SDK requires the workload to adopt it, so it is **cooperative, not gray-box**, and it costs one
  implementation per language. It therefore cannot replace the Kubernetes flavors for the gray-box MAS
  that IoC targets.
- The container supervisor requires the image to be rebuilt or rebased, so it cannot mediate a MAS
  delivered as an opaque running container that the adopter may not repackage.

**How the supervisor gets the child's traffic is not settled by this ADR.** Two sub-modes are on the
table and they differ in strength, not just in mechanism: **delegated**, where the supervisor sets
proxy environment variables for the child (simple, no extra capability, but a client library that
ignores proxy configuration bypasses it), and **transparent**, where the supervisor redirects the
child's traffic inside the container's own network namespace (genuinely non-bypassable, but needs an
added capability at container start). Which is the default, and whether the delegated mode may ship at
all given the project's non-bypassability claim, is tracked as
`ioc-scaling-enforcement-proxy-df5.1`.

## Consequences

- **The `Disposition` contract must be specified before any flavor is built.** It is now implemented
  five times; a late specification means fivefold rework. This raises the contract from "a task under
  an epic" to the roadmap's highest-leverage item (`ioc-scaling-enforcement-proxy-2my`).
- **A shared mediation abstraction is needed early**, or the Envoy-filter, Cilium, and supervisor
  paths will grow three copies of the same submit-and-apply logic
  (`ioc-scaling-enforcement-proxy-8pu`). Cheapest to draw before any of them exists — and the
  supervisor is the strongest argument for drawing it, since it is the first flavor that is neither an
  Envoy filter nor a cluster data plane and must reuse the core or duplicate it wholesale.
- **Cilium, the container supervisor, and the interceptor SDK each get a dedicated epic.** The SDK
  epic supersedes discussion `ioc-scaling-enforcement-proxy-fse`, which explored the idea; the
  supervisor epic is `ioc-scaling-enforcement-proxy-df5`.
- Per-language SDK cost is real and recurring. Python first; a second language is a deliberate
  investment decision, not a given. **The supervisor has no such cost** — it is one binary, and the
  child process's language is irrelevant to it, which is the practical reason it can cover a
  polyglot MAS that the SDK would charge per runtime.
- The supervisor makes the **standalone Go proxy data plane** load-bearing rather than a dev
  convenience: it is the same mediation core without Envoy, packaged as an entrypoint.
- `deployments/` carries Helm charts and manifests for the cluster flavors including Cilium, and the
  base images and entrypoint guidance for the supervisor flavor; `sdk/` carries the interceptor SDKs.
- The SDK's standing as tooling versus product is tracked by
  `ioc-scaling-enforcement-proxy-p6g`; this ADR settles only its status as a supported data path.
