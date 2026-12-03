# 0007 — Six deployment flavors, one `Disposition` contract

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — *four flavors when first accepted; the container-supervisor flavor was added
and this ADR rewritten in place on 2026-07-30, and the SLIM mediation endpoint added the same day
(see [0010](0010-slim-mediation-endpoint-flavor.md)).* · **Naming superseded** 2026-08-13 by [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) — the Enforcement contract is now `ioc.cf.enforcement.v1`; `ioc.ce.v1` is kept below as the historical record · **Delivery scope re-targeted** 2026-08-14 by [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) — the six-flavor enumeration below is **unchanged**; 0016 decides only which three of them the December 2026 prototype carries, and that eBPF stays additive rather than being promoted · **Supervisor interception mode settled** 2026-08-28 by [0017](0017-the-container-supervisor-mediates-transparently-only.md) — the question this ADR explicitly left open is closed: the supervisor ships **transparent-only**, and the delegated environment-variable mode does not ship at all · **eBPF row re-targeted** 2026-08-28 by [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) — the six-flavor enumeration is again unchanged, but the proxy ships **no privileged eBPF loader**: it consumes eBPF-derived signal produced by tooling it does not own · **Component naming settled** 2026-08-31 by [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) — the per-deployment component this ADR never named is the **mediation adapter**, the only per-flavor part; the sixth flavor's adapter is renamed the **AgentBridge** and "SLIM mediation endpoint" is retired as a component name. The six-flavor enumeration is **unchanged**, and so is the *(default)* marker in the table below as a historical record · **Default flavor re-targeted** 2026-08-31 by [0023](0023-the-agentbridge-is-the-default-flavor.md) — the **AgentBridge** is now the default flavor and December's lead deliverable; **Kubernetes remains the primary production substrate**, which this ADR states in the same sentence but is a separate claim · **Non-bypassability claim qualified** 2026-09-02 by [0025](0025-the-agentbridge-mediates-with-slim-alone.md) — consequence 5's *"non-bypassability comes from SLIM's own control plane"* is **strong in design, contingent in fact**: the subscription ACL it rests on could not be found shipped (`-t5u`). The six-flavor enumeration is again unchanged · **Adapter accounting clarified** 2026-09-04 — the sixth flavor in the table below (**eBPF**) has **no mediation adapter and no way to apply a `Disposition`**; 0021's three named adapters plus Cilium's and the SDK's deferred slots make **five slots for six flavors**. This ADR's enumeration stands; see `../architecture.md` §"Six flavors, five adapter slots" · **The data-plane language is settled** 2026-09-07 by [0027](0027-the-agentbridge-runs-natively-in-rust.md) and [0028](0028-rust-is-the-data-plane-language.md) — the mediation core and all three mediation adapters are **Rust**; the control plane, the audit BFF and schema ownership stay **Go**. This closes the **container supervisor's** data-plane language, which the 2026-08-31 annotation to the *"standalone Go proxy data plane"* consequence below left open on `-02j.3`; that annotation is extended in place rather than rewritten. The six-flavor enumeration is unchanged once more, and what the supervisor's `block` form is remains open on `-x8v`

**Language placement amendment — 2026-09-10:** [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
supersedes the Rust placement recorded above. The shared core and named adapters use Go; the
six-flavor set and all coverage boundaries remain unchanged.

> **Implementation clarification — 2026-09-17:** The six-flavor set is a historical target catalog, not six implemented mediation adapters. eBPF has no adapter or proxy-owned loader under 0018. Current code/coverage is in the architecture; current language is Go under 0030.

> **Historical implementation-count clarification — 2026-09-17:** References below to six
> contract implementations or sixfold rework describe the original risk, not the current design
> or a count of shipped adapters. ADRs 0021/0030 require one shared Go mediation core. The
> published CF API exists; current field gaps and adapter coverage are documented in
> [the enforcement contract](../specs/enforcement-contract.md) and
> [architecture](../architecture.md).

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

There is finally a shape that none of the above reaches, because it is not on HTTP at all: a MAS
whose agents talk over **SLIM**. L9 names *"A2A over SLIM"* as its exemplar transport, and AGNTCY
ships transports for both A2A and MCP over it. Since SLIM encrypts payloads end-to-end with MLS, no
amount of network position helps — mediating it means being a SLIM endpoint. That reasoning is
[0010](0010-slim-mediation-endpoint-flavor.md); this ADR records only that it is a flavor.

## Decision

Ship **six deployment flavors**, all implementing the **same submit/`Disposition` contract**
([0001](0001-mediation-and-disposition-at-the-mas-boundary.md)):

| Flavor | Mediation mechanism | Trace propagation | Primary use |
|---|---|---|---|
| **Sidecar + Envoy filter** *(default)* *(→ no longer the default; the **AgentBridge** is, [0023](0023-the-agentbridge-is-the-default-flavor.md). Still the flavor for the primary production substrate)* | Injected per-workload sidecar running an Envoy HTTP filter — the **Envoy filter adapter** since [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) | Envoy filter preserves/creates/forwards `traceparent` | **Kubernetes — the primary production target** |
| **eBPF** | Host-level interception and process discovery | eBPF propagates W3C trace context | Kubernetes clusters where sidecar injection is unwanted |
| **Cilium** | Cilium's eBPF data plane as the interception point | Cilium-native flow visibility into CF ingestion | Clusters standardized on Cilium |
| **Container supervisor** | A supervisor process running as PID 1 **inside the agent's container**, which spawns and owns the agent process and mediates its traffic | Supervisor creates/forwards `traceparent` at the container boundary, as Envoy does | **Containerized MAS without Kubernetes** — compose, single host, edge, design-partner trials |
| **Interceptor SDK** | In-process interception of outbound calls | In-process `traceparent` propagation | **Development and testing**; demos, notebooks |
| **SLIM mediation endpoint** *(→ renamed the **AgentBridge** 2026-08-31, [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md); now the **default** flavor, [0023](0023-the-agentbridge-is-the-default-flavor.md))* | A first-class SLIM application that **terminates sessions on both sides** and relays, moderating the governed channels | `traceparent` in SLIM message metadata, plus the L9 episode URN | **MAS communicating over SLIM** — L9 group episodes, A2A over SLIMRPC, MCP over SLIM |

Five consequences of "one contract" are load-bearing and deliberate:

1. **Kubernetes is the primary target.** The sidecar + Envoy flavor is the default and the one the
   roadmap treats as production. *(Split 2026-08-31 by
   [0023](0023-the-agentbridge-is-the-default-flavor.md): these were two claims in one sentence.
   Kubernetes **remains** the primary production substrate served by this flavor; the **default
   flavor** — the one built, demonstrated and documented first — is now the AgentBridge.)*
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
5. **The SLIM endpoint is the first flavor that changes the mediated transport**, not just the
   mechanism. The other five all speak HTTP and differ in where they stand; this one speaks a
   different protocol, and its non-bypassability comes from SLIM's own control plane — the channel
   manager admits participants and the controller owns the routes — rather than from packet capture.
   **Amended 2026-09-02 by [0025](0025-the-agentbridge-mediates-with-slim-alone.md):** that last
   clause is **strong in design and contingent in fact.** The controller-owned subscription ACL it
   rests on could not be found shipped — `agntcy/slim` #1554 states that *"any service connected to a
   SLIM node can subscribe to any name without restriction"* — so do not read this point as an
   established property (`-t5u`). **Mediation is unaffected; only the strength of the claim is.**

Three limitations are stated plainly rather than hidden:

- The SDK requires the workload to adopt it, so it is **cooperative, not gray-box**, and it costs one
  implementation per language. It therefore cannot replace the Kubernetes flavors for the gray-box MAS
  that IoC targets.
- The container supervisor requires the image to be rebuilt or rebased, so it cannot mediate a MAS
  delivered as an opaque running container that the adopter may not repackage.
- The SLIM endpoint terminates MLS, so governed traffic is end-to-end encrypted between each agent
  and the **enforcement domain** rather than between the agents themselves. That is the price of
  `modify` and `inject` on a protocol designed to be opaque in the middle, and it is stated in
  [0010](0010-slim-mediation-endpoint-flavor.md) rather than buried.

**How the supervisor gets the child's traffic is not settled by this ADR.** *(Settled 2026-08-28 by
[0017](0017-the-container-supervisor-mediates-transparently-only.md): **transparent only**; the
delegated mode does not ship, and the flavor is unavailable where the host refuses the added
capability. The paragraph below is kept as the historical statement of the question.)* Two sub-modes are on the
table and they differ in strength, not just in mechanism: **delegated**, where the supervisor sets
proxy environment variables for the child (simple, no extra capability, but a client library that
ignores proxy configuration bypasses it), and **transparent**, where the supervisor redirects the
child's traffic inside the container's own network namespace (genuinely non-bypassable, but needs an
added capability at container start). Which is the default, and whether the delegated mode may ship at
all given the project's non-bypassability claim, is tracked as
`ioc-scaling-enforcement-proxy-df5.1`.

## Consequences

- **The `Disposition` contract must be specified before any flavor is built.** It is now implemented
  **six** times; a late specification means sixfold rework. This raises the contract from "a task
  under an epic" to the roadmap's highest-leverage item (`ioc-scaling-enforcement-proxy-2my`). The
  SLIM flavor adds a requirement to it: the submitted item needs a **transport discriminator** and
  room for SLIM addressing, so `ioc.ce.v1`'s transport-cleanliness becomes load-bearing rather than
  stylistic.
- **A shared mediation abstraction is needed early**, or the Envoy-filter, Cilium, supervisor, and
  SLIM paths will grow four copies of the same submit-and-apply logic
  (`ioc-scaling-enforcement-proxy-8pu`). Cheapest to draw before any of them exists — and the SLIM
  endpoint is now the strongest argument for drawing it, because it is not merely a different place
  to stand but a different protocol, so it **cannot** be made into an Envoy filter and must reuse a
  transport-neutral core or duplicate it wholesale.
- **Cilium, the container supervisor, and the interceptor SDK each get a dedicated epic.** The SDK
  epic supersedes discussion `ioc-scaling-enforcement-proxy-fse`, which explored the idea; the
  supervisor epic is `ioc-scaling-enforcement-proxy-df5`.
- Per-language SDK cost is real and recurring. Python first; a second language is a deliberate
  investment decision, not a given. **The supervisor has no such cost** — it is one binary, and the
  child process's language is irrelevant to it, which is the practical reason it can cover a
  polyglot MAS that the SDK would charge per runtime.
- The supervisor makes the **standalone Go proxy data plane** load-bearing rather than a dev
  convenience: it is the same mediation core without Envoy, packaged as an entrypoint.
  *(Corrected 2026-08-31: the **language** in this bullet was never decided. The supervisor's
  observation prototype is **Rust**, and which runtime hosts the mediation core is open on `-02j.3`.
  The claim that survives is the structural one — the supervisor packages the same mediation core as
  an entrypoint rather than as a sidecar, and since
  [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) the only per-flavor part of
  it is the **supervisor adapter**.)*
  *(Settled 2026-09-07 by [0028](0028-rust-is-the-data-plane-language.md): the supervisor's data
  plane is **Rust** — the same language as the mediation core and the other two adapters. So read
  "standalone **Go** proxy data plane" above as retired wording and `-02j.3` as closed. The
  structural claim the 2026-08-31 correction preserved is unchanged, and it was always the half that
  held. Note what 0028 did **not** answer: the supervisor's `block` form is still unspecified and
  still described two incompatible ways across the documents (`-x8v`) — deciding the language removed
  a variable from that question rather than resolving it.)*
- `deployments/` carries Helm charts and manifests for the cluster flavors including Cilium, the
  base images and entrypoint guidance for the supervisor flavor, and the SLIM endpoint's deployment
  and control-plane configuration; `sdk/` carries the interceptor SDKs.
- **SLIM is the project's first dependency outside the IoC portfolio** — the protocol, its bindings,
  and the controller and channel-manager APIs are owned by AGNTCY. See `dependencies.md` row P9.
- The SDK's standing as tooling versus product is tracked by
  `ioc-scaling-enforcement-proxy-p6g`; this ADR settles only its status as a supported data path.
