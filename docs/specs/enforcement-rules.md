# Spec — Enforcement Rules

The proxy **mediates** in-scope L9 conversations and tool calling, submits each item to the
**Enforcing Cognition Fabric APIs**, and **applies the returned `Disposition`**. The proxy is
mechanism; the decision belongs to a Cognition Engine
([decision 0001](../decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)).

The normative CFN v1 contract is [ADR 0033](../decisions/0033-cfn-enforcement-contract-v1.md) and
[`enforcement-contract.md`](enforcement-contract.md). This page defines how the proxy applies that
contract; it does not add local policy decisions.

## The loop

For every mediated item:

1. **Mediate** — be in the path and **buffer** the L9 message or tool call, so the whole item is
   available before it takes effect. Buffering is what makes `modify` possible at all. **What it
   costs depends on the transport, and the default flavor is the cheap case.** *Corrected 2026-09-04:
   this step read "On the default flavor this is the Envoy Go HTTP filter buffering the body… it is
   where the live-path latency budget is spent" — which described the **sidecar + Envoy** flavor after
   [decision 0023](../decisions/0023-the-agentbridge-is-the-default-flavor.md) had made the
   **AgentBridge** the default, and the AgentBridge is the one flavor with no Envoy filter at all.*
   - **On HTTP flavors** (sidecar + Envoy, supervisor, SDK): the Envoy Go HTTP filter — or the
     equivalent adapter — buffers the body, and that is where a real share of the live-path latency
     budget is spent.
   - **On the AgentBridge (the default):** a SLIM message is already a discrete unit, so there is no
     body to stream and buffering **costs nothing**. The live-path budget is the **CF round trip
     alone** ([`slim-mediation.md`](slim-mediation.md)).
2. **Submit** through the Enforcing CF APIs. Since
   [decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)
   the submit is **reference-only** — MAS, source and destination agent, and trace ID — so it
   identifies the mediated item rather than carrying it. `workspace_id` is resolved inside CFN and
   is not exposed to the proxy. `mediation_item_id` is deferred from v1. The proxy does not enrich
   the request from fabric state: CF resolves content from what it has ingested, attaches trajectory
   context server-side before a CE sees it, and Cognition Store findings reach the decision through
   the CEs.
3. **Receive a `Disposition`.** The call is **blocking**, with a configurable end-to-end deadline
   covering the whole **CF** round-trip and network time. The current proxy default is **two
   seconds**, but the value is operational configuration rather than a hardcoded contract constant.
   Since
   [decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) that
   budget is a CF-side **aggregate**: CF selects, invokes, orders and aggregates the CEs inside it, so
   the timeout is not the slowest single CE's verdict latency and its internal composition is not ours
   to control (`ioc-scaling-enforcement-proxy-2my.6`).
4. **Apply** it, exactly as returned.
5. **Record** the outcome in the [request log](request-log.md), and **emit** the correlated trace to
   CF ingestion over the [Tracing contract](tracing-contract.md). The emit is asynchronous and must
   never gate step 4. *This rule survives the reference-only submit intact under the proxy's
   proposed resolution of `-2my.4` — **CF buffers and waits server-side** within the `GetDisposition`
   timeout, so the ordering requirement is absorbed CF-side rather than by serialising the emit
   ahead of step 2. This remains deferred CFN-side behavior, not a v1 request field.*

## Dispositions

| Disposition | Behavior | Evidence required |
|---|---|---|
| **allow** | Forward the item unchanged to its destination. | Record shows `allow` and that the original form was forwarded. |
| **block** | Stop the item synchronously. The upstream call or message delivery **must not happen**, and the caller receives a clear denial — on HTTP paths, an Envoy **local `403`**; on SLIM, the transport-native forms in [`slim-mediation.md`](slim-mediation.md). **A denial must be explicit on every transport**: silent non-delivery is not an implementation of `block`, because it is indistinguishable from a network fault. | Record must reflect that the upstream was never called. A CE policy-derived block carries `denial_reason` and `deciding_component_identity`; it may include the optional diagnostic `reason`. A transport failure is recorded as degradation instead. |
| **modify** | **Forbidden in v1.** Future target: the item is amended; the amended form is what takes effect. | Future contract must carry both the submitted and applied form. |
| **inject** | **Forbidden in v1.** Future target: one or more additional messages are added to the L9 interaction. | Future contract must identify every injected message and mark its origin as the fabric. |

**`allow` and `block` are the only v1 actions; `modify` and `inject` are named but forbidden**
([decision 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md), 2026-08-12).
The two rows above therefore describe **future target-state** semantics only. The wire names the
enum values for forward compatibility, but CFN MUST NOT return them in v1. A proxy receiving either
value fails explicitly and never downgrades it to `allow` or `block` ([ADR 0033](../decisions/0033-cfn-enforcement-contract-v1.md)).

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
  *without* a disposition rather than attributing it to a CE. **That posture is `block` by default**
  ([decision 0020](../decisions/0020-fail-closed-is-the-default-posture.md), 2026-08-28); fail-open
  is supported but must be configured explicitly. The resulting denial is a real `block` and obeys
  the row above — **explicit on every transport**, never a silent drop — and the record must name
  which of the three triggers fired, so a spike in blocks is attributable without correlating
  against another system (`ioc-scaling-enforcement-proxy-06w.1`).
- **A CE policy-derived block requires a denial reason.** `denial_reason` is
  `DEVIATES_FROM_INTENT`, `MISSING_CONTEXT`, or `POLICY_VIOLATION`; `reason` is an optional
  diagnostic string. Every v1 disposition identifies its decision source in
  `deciding_component_identity`: either the CE whose verdict CFN selected or the CFN aggregation
  component when its policy determines the outcome. A timeout, unavailable dependency, unresolved
  reference, or contract error is a transport failure, not a CE denial, and is recorded as
  degradation instead.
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
  container supervisor, the interceptor SDK, and the AgentBridge all implement this same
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

## Deferred from v1

- `mediation_item_id` and the associated ingestion-ordering protocol;
- content, replacement, patch, and attribution semantics for `modify`/`inject`;
- transport-specific discriminators and SLIM addressing;
- a normative registry of `extra` keys. Unknown keys are ignored and cannot change authorization in
  v1.

*Settled since the last revision:* whether the proxy may apply a **local fast-path rule** — it may
not ([0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md), closing `x3h`) —
and the **value** of the no-disposition posture, which is **fail-closed by default**
([0020](../decisions/0020-fail-closed-is-the-default-posture.md), 2026-08-28, completing 0012).

Implementations must follow [ADR 0033](../decisions/0033-cfn-enforcement-contract-v1.md) and the
normative closure in [`enforcement-contract.md`](enforcement-contract.md). See
[`tracing-contract.md`](tracing-contract.md) for the Tracing contract behind step 5.
