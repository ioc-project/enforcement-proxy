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
   so it identifies the mediated item rather than carrying it. The proposed `mediation_item_id`
   extension would identify one exact item within that trace once CF accepts it. The proxy does not enrich it from
   fabric state: CF resolves content from what it has ingested, attaches trajectory context
   server-side before a CE sees it, and Cognition Store findings reach the decision through the CEs.
3. **Receive a `Disposition`.** The call is **blocking**, on a timeout that budgets the whole **CF**
   round-trip (0011). Since
   [decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) that
   budget is a CF-side **aggregate**: CF selects, invokes, orders and aggregates the CEs inside it, so
   the timeout is not the slowest single CE's verdict latency and its internal composition is not ours
   to control (`ioc-scaling-enforcement-proxy-2my.6`).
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

**`allow` and `block` are the initial delivery; `modify` and `inject` are deferred**
([decision 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md), 2026-08-12).
The two rows above therefore describe **target-state** semantics with no implementation behind them
yet, and none on the wire either — the response surface agreed with CF carries `modify` as TBD and
does not enumerate `inject` at all ([0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)).
They are deferred, **not dropped**: they remain what the fabric's Enforcing tier asks of an in-path
component, and the contract must reserve room so adding them later is not a breaking change
(`ioc-scaling-enforcement-proxy-2my.5`).

## Correctness requirements

- **Apply, do not reinterpret.** The proxy enacts the disposition it received. It does not upgrade
  a `modify` to a `block`, or silently drop an `inject` it cannot place. **This binds during the
  deferral too:** a build that implements only `allow` and `block` and receives something else must
  **fail explicitly**, never downgrade to the nearest outcome it happens to support.
- **The proxy never decides — it only applies**
  ([decision 0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md), which
  closes the `x3h` disagreement). No local fast-path rule, no local policy evaluation, and no local
  inspection of an item that changes what happens to it. When no `Disposition` arrives — timeout, CF
  unreachable, or an unresolvable reference — the proxy applies a **static, deployment-configured
  posture** that must not inspect the item, and the record must show the outcome was applied
  *without* a disposition rather than attributing it to a CE. The posture itself is still open
  (`ioc-scaling-enforcement-proxy-2my.1`).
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

- **The fail-open versus fail-closed posture.** [Decision 0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md)
  fixed its *shape* — static, deployment-configured, item-blind, and visible in the record — but not
  its default value. Open under `ioc-scaling-enforcement-proxy-2my.1`.
- **Room in the contract for the deferred dispositions.** `modify`'s replacement-versus-patch
  question and `inject`'s attribution are deferred with them
  ([0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md)), but the reserved
  enum values and content slot that keep their later arrival non-breaking are **not** deferred —
  they land with the contract (`ioc-scaling-enforcement-proxy-2my.5`).
- **Whether step 5's emit can stay asynchronous for mediated items.** A reference-only submit means
  CF can only resolve the item if its content has already been ingested, which points at an ordering
  requirement this loop currently forbids (`ioc-scaling-enforcement-proxy-2my.4`).

*Settled since the last revision:* whether the proxy may apply a **local fast-path rule** — it may
not ([0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md), closing `x3h`).

Until the contract lands, implementations should treat the loop above as its shape and stub the
message types. See [`enforcement-contract.md`](enforcement-contract.md) for the Enforcement contract and
[`tracing-contract.md`](tracing-contract.md) for the Tracing contract behind step 5.

## HTTP harness boundary

Until the L9/tool-call schema exists, the standalone HTTP adapter only mediates explicitly configured
paths with caller-supplied `MediationMetadata`. Unconfigured HTTP passes through and no generic HTTP
request is named an L9 message or tool call. This preserves the data-plane loop without inventing a
classification contract; a future official adapter supplies that metadata.
