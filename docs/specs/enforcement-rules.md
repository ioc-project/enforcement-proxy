# Spec — Enforcement Rules

The proxy **mediates** in-scope L9 conversations and tool calling, submits each item to the
**Enforcing Cognition Fabric APIs**, and **applies the returned `Disposition`**. The proxy is
mechanism; the decision belongs to a Cognition Engine
([decision 0001](../decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)).

## The loop

For every mediated item:

1. **Mediate** — be in the path and **buffer** the L9 message or tool call, so the whole item is
   available before it takes effect. On the default flavor this is the Envoy Go HTTP filter
   buffering the body; buffering is what makes `modify` possible, and it is where the live-path
   latency budget is spent.
2. **Submit** through the Enforcing CF APIs. Since
   [decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)
   the submit is **reference-only** — workspace, MAS, source and destination agent, and trace ID —
   so it identifies the mediated item rather than carrying it. The proxy does not enrich it from
   fabric state: CF resolves content from what it has ingested, attaches trajectory context
   server-side before a CE sees it, and Cognition Store findings reach the decision through the CEs.
3. **Receive a `Disposition`.** The call is **blocking**, on a timeout derived from the slowest
   in-scope CE (0011).
4. **Apply** it, exactly as returned.
5. **Record** the outcome in the [request log](request-log.md), and **emit** the correlated trace to
   CF ingestion over the [Tracing contract](tracing-contract.md). The emit is asynchronous and must
   never gate step 4.

## Dispositions

| Disposition | Behavior | Evidence required |
|---|---|---|
| **allow** | Forward the item unchanged to its destination. | Record shows `allow` and that the original form was forwarded. |
| **block** | Stop the item synchronously. The upstream call or message delivery **must not happen**, and the caller receives a clear denial — on HTTP paths, an Envoy **local `403`**; on SLIM, the transport-native forms in [`slim-mediation.md`](slim-mediation.md). **A denial must be explicit on every transport**: silent non-delivery is not an implementation of `block`, because it is indistinguishable from a network fault. | Record must reflect that the upstream was never called, plus the block reason. |
| **modify** | The item is **amended**; the amended form is what takes effect. | Record must carry **both** the submitted and the applied form, so the amendment is reconstructable. |
| **inject** | One or more **additional messages** are added to the L9 interaction, alongside the original item. | Record must identify every injected message and mark its origin as the fabric rather than an agent. |

`modify` and `inject` are first-class outcomes, not extensions — they are what the fabric's
Enforcing tier asks of an in-path component.

## Correctness requirements

- **Apply, do not reinterpret.** The proxy enacts the disposition it received. It does not upgrade
  a `modify` to a `block`, or silently drop an `inject` it cannot place.
- **Amendments must be reconstructable.** A faulty `modify` or `inject` silently puts content into
  an agent conversation that no participant said, corrupting the trajectory CF reconstructs and
  any CE finding built on it. Carrying both forms in the record is what makes this detectable
  (`ioc-scaling-enforcement-proxy-9fx`).
- **One disposition per mediated item.** Exactly one place applies it, so the path stays auditable.
- **No fabric read on the live path.** The loop above contains no fabric lookup: the proxy's only
  outbound calls are the submit and the (asynchronous) trace emit. Adding a trajectory or
  Cognition Store read would reintroduce latency the architecture deliberately removed
  ([`../architecture.md`](../architecture.md), `ioc-scaling-enforcement-proxy-bpj`).
- **Identical semantics across every deployment flavor.** Sidecar + Envoy, eBPF, Cilium, the
  container supervisor, the interceptor SDK, and the SLIM mediation endpoint all implement this same
  loop ([decision 0007](../decisions/0007-deployment-flavors.md)). Where a transport has no direct
  analogue of an HTTP behaviour — `block` being the clearest case — the transport-native form is
  specified, not improvised.
- **A disposition the transport cannot express is a failure, not a downgrade.** If the payload is
  opaque to the mediating component, it may not silently reduce a `modify` or an `inject` to
  something it can do. This follows from *apply, do not reinterpret*, and it is what stops
  metadata-only positions from claiming enforcement they cannot deliver
  ([`slim-mediation.md`](slim-mediation.md)).
- **eBPF, Envoy filters, and the Wasm injector do not decide.** They carry mediation and trace
  propagation into CF ingestion
  ([decision 0009](../decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md),
  superseding [0002](../decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md)).

## Not yet specified

- The **`Disposition` message shape**. [Decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)
  settled the submit (reference-only, proto, blocking) and settled `allow` and `block`, but whether
  `modify` returns a replacement or a patch is still open, `modify` as agreed carries no content to
  apply, **`inject` is not in the agreed response surface at all**, and the **fail-open versus
  fail-closed default** is unspecified. Until that closes, this page's `modify` and `inject` rows
  describe intended semantics with no wire form behind them. See
  [`ce-grpc-contract.md`](ce-grpc-contract.md) and `ioc-scaling-enforcement-proxy-2my`.
- **Whether step 5's emit can stay asynchronous for mediated items.** A reference-only submit means
  CF can only resolve the item if its content has already been ingested, which points at an ordering
  requirement this loop currently forbids.
- Whether the proxy may apply a **local fast-path rule** alongside CE dispositions, to bound
  latency. Tracked by `ioc-scaling-enforcement-proxy-x3h`.

Until the contract lands, implementations should treat the loop above as its shape and stub the
message types. See [`ce-grpc-contract.md`](ce-grpc-contract.md) for the Enforcement contract and
[`tracing-contract.md`](tracing-contract.md) for the Tracing contract behind step 5.
