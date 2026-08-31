# Spec — The Enforcement contract: Cognition Fabric API tiers and `ioc.cf.enforcement.v1`

Pointer-spec for how the proxy reaches **CF**. The proxy's peer on this contract is the Enforcing
Cognition Fabric APIs; **CF** calls the Cognition Engines behind them
([decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). The
byte-level contract is committed with the proto sources when the API lands.

This is the **Enforcement** contract — one of the proxy's two contracts against CF. The other is the
emit-only **Tracing** contract, [`tracing-contract.md`](tracing-contract.md).

## The three tiers

The fabric exposes three API tiers to Cognition Engines. They form a **capability ladder**, and only
one of them involves this proxy. This table is the canonical form of the ladder — the architecture
page keeps only a summary of it ([`../architecture.md`](../architecture.md)):

| Tier | Reads MAS data | Talks to the MAS | Changes what the MAS does | Needs the proxy in-path | Named consumers |
|---|---|---|---|---|---|
| **Analytics CF APIs** | yes | **no** | no | no | Security Detections, CASA |
| **Active CF APIs** | yes | yes — messages; tool calling is **read-only** | no | no | fact-checking CE, Interrogation for Detective Agent CE |
| **Enforcing CF APIs** | yes | yes | **yes — block / modify / inject** | **yes** | Detective Investigations enforcement layer, CASA |

The Enforcing tier *"need[s] the enforcement proxy to be in-the-middle of the agent interaction and
have the ability to determine what to do (block/modify)."* **That tier is this project's surface.**
The Analytics and Active tiers do not require an in-path component and are not ours to build — though
the traces the proxy emits over the [Tracing contract](tracing-contract.md) feed what Analytics
exposes.

## The Enforcing-tier exchange

```
proxy  ──  L9 messages / tool calls  ──▶  Enforcing CF APIs  ──▶  Cognition Engine
proxy  ◀──────────  Disposition  ──────────┘
```

The proxy submits the mediated item and applies the returned `Disposition` — `allow`, `block`,
`modify`, or `inject`. See [`enforcement-rules.md`](enforcement-rules.md) for the apply semantics
and [decision 0001](../decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) for why the
proxy applies rather than decides.

## What a CE is

A **standalone gRPC service**, not code running inside the proxy — and **not something the proxy
dials.** See [decision 0004](../decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md)
for why it is out-of-process (isolation, polyglot, independent release), and
[decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) for why
reaching it is CF's job: CE selection, fan-out, ordering, and aggregation into a single `Disposition`
all happen CF-side. The proxy holds no CE connection, no CE registry, and no CE chain.

## `ioc.cf.enforcement.v1` at a glance

The wire form beneath the Enforcing tier:

- Versioned proto package **`ioc.cf.enforcement.v1`**, service **`Enforcement`**, committed so every
  implementation generates or vendors the same contract. Named for CF, the party the proxy calls —
  see [decision 0014](../decisions/0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md),
  which renamed it from `ioc.ce.v1`.
- Core calls:
  - **`GetDisposition`** — submits the mediated item by reference and returns the `Disposition`.
  - **`GetInfo`** — capability and metadata. **Open:** on a CF-facing contract this has to describe
    CF's *aggregate* enforcement capability across the CEs behind it, not one CE's. Semantics are a
    question for CF (0014).
- Deliberately **transport-clean**: request and decision messages carry no Envoy types. They are a
  semantic mirror of the proxy's domain types, which is what lets the same contract serve all six
  deployment flavors ([decision 0007](../decisions/0007-deployment-flavors.md)). Since
  [decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md) added a flavor that is not on
  HTTP at all, this is now a hard requirement rather than a stylistic one.
- Admin and filter handling remain proxy-side. **Chain orchestration does not** — it moved to CF with
  [decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md).

## The agreed shape — settled 2026-08-12 with the CF team lead

The load-bearing question — **does the submit carry content, or a reference to content?** — is
answered: **a reference.** The call is **proto, not REST** (one IDL across the teams), and
**blocking** — the proxy submits and waits on the live path. Recorded as
[decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md),
which closes `ioc-scaling-enforcement-proxy-2my.2`.

**Request:** The fields settled on 2026-08-12 are the original identity fields through
`trace_id`. `mediation_item_id` is the Enforcement Proxy's proposed extension under review; it must
not be read as an accepted CF contract field until CF agrees to it.

```
{
  "extra":   { str: str },   // generic key/value map — see "The extra envelope" below   // proposed
  "payload": {
    "workspace_id":         UUID4,
    "mas_id":               UUID4,
    "source_agent_id":      str,
    "destination_agent_id": str,
    "trace_id":             UUID4 | str,
    "mediation_item_id":    UUID7           // proposed
  }
}
```

**Response:**

```
{
  "action":  "allow" | "block"                  // settled 2026-08-12
           | "modify" | "inject",               // proposed: defined, MUST NOT be returned in v1
  "modify":  bool,                              // optional
  "content": <reserved>                         // proposed: reserved slot for amended / injected content
}
```

No message body, no tool name, no arguments: **CF resolves content from what it has already
ingested** and attaches trajectory context server-side before a CE is invoked. `workspace_id` and
`mas_id` are agreed as fields, but their **definition is an IoC-portfolio question** — they must mean
the same thing across T3s, not only when calling CF. `trace_id` is the join key, and the proxy must
be able to **observe** it in order to coordinate spans, which couples this contract to
[`tracing-contract.md`](tracing-contract.md).

### Item-level correlation *(the proxy's chosen proposal for `-2my.3`; pending CF agreement)*

`trace_id` identifies a conversation, not the one message or tool call whose delivery the proxy is
holding open. The Enforcement Proxy's chosen proposal is to add an opaque **`mediation_item_id`**
for every mediated item. If CF agrees, the mediating component would mint it **once**, after
identifying the complete item, and use that same value in both the blocking `GetDisposition` request
and the corresponding `TraceItem` sent to CF ingestion.

- The proposed `mediation_item_id` is an opaque, globally unique **UUIDv7**. It is not derived from
  a trace ID or payload content. A retry for the same mediated item reuses its ID; a different item
  receives a new one.
- CF would need to index the ingested item by this value and resolve the reference in
  `GetDisposition` against it. That is the acceptance condition, not an implemented behavior.
- `trace_id` and `span_id` remain tracing correlation: they answer *which trace and operation* the
  item belongs to. Neither replaces `mediation_item_id`.

If accepted, this would remove ambiguity in a multi-span turn without depending on a particular
tracing implementation. It would **not** solve the separate ingestion-order problem: CF would still
need the `TraceItem` indexed before it could resolve a reference-only submit (`-2my.4`).

### Ingestion ordering *(the proxy's chosen proposal for `-2my.4`; pending CF agreement)*

A reference-only submit on a blocking call needs the content to have reached CF ingestion first,
while [`enforcement-rules.md`](enforcement-rules.md) step 5 makes the trace emit **asynchronous** and
forbids it from gating the apply. Four options were weighed on 2026-08-28; the proxy's position is
the fourth.

**Proposed: CF buffers and waits server-side, inside the `GetDisposition` timeout.** The emit stays
asynchronous, step 5 is untouched, and the proxy makes exactly one blocking call. Where the
referenced item has not yet been indexed, CF holds the call until it lands or the timeout expires,
rather than answering immediately with a *not-yet-resolvable* status.

Why the other three were not chosen:

| Option | Why not |
|---|---|
| Ordered/synchronous emit for mediated items | Entirely proxy-side and needs no CF agreement, but puts **two serialised network waits** on the live conversation path and requires amending step 5. Directly enlarges `-bpj` |
| CF returns *not-yet-resolvable*; the proxy applies its posture | Simplest contract, but since [decision 0020](../decisions/0020-fail-closed-is-the-default-posture.md) made **fail-closed** the default, every ingestion lag would become a **blocked message** — availability driven by trace-pipeline timing rather than by any cognition decision |
| Submit carries a minimal payload | Removes the problem outright, but cuts against [decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)'s reference-only shape agreed with the CF team lead, so it needs that ADR amended rather than a spec edit |

**This is the option that asks the most of CF**, so it is the one most likely to be pushed back on.
If CF declines, the fallback is the *not-yet-resolvable* response — and the consequence recorded in
[decision 0020](../decisions/0020-fail-closed-is-the-default-posture.md) applies: that outcome would
warrant revisiting the fail-closed default.

### Reserved room for `modify` and `inject` *(the proxy's chosen proposal for `-2my.5`; pending CF agreement)*

Both dispositions are deferred out of the initial delivery
([decision 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md)) but remain the
target, so the contract has to leave room for them. Reserving that room is **not** deferred — it
lands with the contract, because retrofitting it later is a wire-breaking change across six
implementations.

**Proposed: name them, and forbid them.** `MODIFY` and `INJECT` are **defined enum values** rather
than reserved numbers, with two rules on the wire:

- **CF MUST NOT return `MODIFY` or `INJECT` in `v1`.**
- **A proxy that receives one MUST fail explicitly** as a protocol error. It must never downgrade to
  the nearest outcome it supports — the *apply, do not reinterpret* rule in
  [`enforcement-rules.md`](enforcement-rules.md) binds during the deferral too.
- A **reserved `content` slot** in the response carries amended or injected content when the
  deferral is lifted. It is unused in `v1`.

Naming them rather than reserving bare numbers makes 0013's *"deferred, not dropped"* visible to
every CE author who reads the proto, and makes a wrongly-returned value fail loudly where an unknown
number would fail ambiguously. Both forms need an explicit unknown-action rule anyway, so naming
costs nothing extra. The deferred **semantics** — replacement versus patch for `modify`, attribution
for an injected message — stay with `-2my.8` and are not answered here.

### The `extra` envelope *(the proxy's chosen proposal for `-2my.7`; pending CF agreement)*

**Proposed: a single generic `str: str` map, governed by a written key registry.** No candidate field
is promoted to first-class in `v1`. Tenant/org identity, the transport discriminator and SLIM
addressing (`-02j.5`), deployment flavor, proxy version, and proxy attestation all travel as
registered keys.

The choice is deliberate and it carries a known risk: **a generic map on a cross-team contract tends
to become an untyped side channel that each CE reads differently.** The registry is what stands
between this envelope and that outcome, so it is a required part of the proposal rather than
documentation that follows it. Three things must land with the contract, and none of them is
optional:

1. **Where the registry lives and who owns it** — one file, in this repository, changed by pull
   request, listing every allocated key with its owner, meaning, value grammar, and status.
2. **Who may allocate a key** — the rule, not the etiquette. An unregistered key is a defect.
3. **How a CE MUST treat an unknown key** — ignore it. A CE may not infer meaning from an
   unrecognised key, and must not fail the item because of one.

Until those three exist, the envelope is unspecified rather than flexible. Tracked as the remaining
work on `-2my.7`.

**Timeout: TBD, and it budgets the whole CF round-trip.** CASA's verdict latency is the input we can
get a number for, but since
[decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) the
budget is a CF-side **aggregate** — CF selects, invokes, orders and aggregates the CEs inside this one
call, so the figure to agree is CF's end-to-end p95, not the slowest single CE's
(`ioc-scaling-enforcement-proxy-2my.6`, `ioc-scaling-enforcement-proxy-bpj`).

The `/disposition` name heard in discussion is **not** a second HTTP surface — but it is no longer mere
vocabulary either: it became the **RPC name**. The wire form is gRPC `ioc.cf.enforcement.v1`
`Enforcement.GetDisposition` returning a `Disposition`
([decision 0014](../decisions/0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md)).

## Still open after 0011

- **CF agreement on `mediation_item_id`.** The proxy has selected the proposed key above, but CF
  must agree that it identifies the exact submitted item before `GetDisposition` uses it. That
  review is the remaining acceptance condition for `-2my.3`.
- **CF agreement on the ingestion ordering.** The proxy's position is *CF buffers and waits
  server-side* (above). It is the option that asks the most of CF and the one most likely to be
  declined; the fallback and its consequence for the fail-closed default are recorded with it.
  `-2my.4`.
- **CF agreement on the reserved room for `modify` and `inject`.** The proxy's position is *named
  enum values, forbidden on the wire in `v1`, plus a reserved `content` slot* (above). The deferred
  semantics — replacement versus patch, attribution for an injected message — stay with `-2my.8`.
  `-2my.5`.
- **The deciding CE's identity has no field.** The agreed response is `{action, modify}`, but
  [decision 0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md) requires the
  audit record to answer "why did this happen?" with *"either a CE identity and a disposition, or an
  explicit degradation event"*, [`request-log.md`](request-log.md) has a **Deciding CE** column, and the
  console renders it. Since
  [decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) leaves
  the proxy no CE-side visibility at all, CF must return it. **Required field on `-2my.1`.**
- **`GetInfo`'s aggregate semantics.** It has to describe CF's combined enforcement capability across
  the CEs behind it, not a single CE's disposition kinds. A question for CF (0014).
- **The `extra` envelope's key registry.** The envelope's *form* is settled as the proxy's position —
  a generic `str: str` map (above) — but the registry that keeps it from becoming an untyped side
  channel does not exist yet: where it lives, who may allocate a key, and the MUST-ignore rule for an
  unrecognised one. Those three land with the contract. `-2my.7`.
- **Transport discriminator and SLIM addressing** (`ioc-scaling-enforcement-proxy-02j.5`). The agreed
  payload is HTTP-shaped — two agent IDs and a trace ID — with no way to tell an HTTP mediation from
  a SLIM one, no room for name triples or session identity, and no field distinguishing a tool call
  from an agent-to-agent message. See [`slim-mediation.md`](slim-mediation.md).

**Settled 2026-08-28 — the failure posture.** When the timeout expires, CF is unreachable, or the
reference does not resolve, the proxy applies **fail-closed by default**: it blocks the item and
records the outcome as applied *without* a disposition, naming which of the three triggers fired.
Fail-open remains supported but must be set explicitly in deployment configuration
([decision 0020](../decisions/0020-fail-closed-is-the-default-posture.md), completing
[0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md)). This is a proxy-side
decision and needed no CF agreement, which is why it landed while the items above are still open.

**One requirement was already settled and must be honored here:** the submitted-item message
**carries trajectory context, attached CF-side** — the proxy submits what it mediated and never
fetches context itself. The message shape has to make room for it, and the Enforcing tier owns
populating it before a CE is invoked. Decided 2026-07-30 against `specs/architecture.pptx`; closes
`ioc-scaling-enforcement-proxy-m5z`, and is a hard input to
`ioc-scaling-enforcement-proxy-2my.1`.

This contract is implemented **six times** — sidecar+Envoy, eBPF, Cilium, the container supervisor,
the interceptor SDK, and the SLIM mediation endpoint — so specifying it late means sixfold rework.
Tracked as `ioc-scaling-enforcement-proxy-2my`.

## Where it lives

The proto and generated client live with the backend API surface — see
[`../../backend/api/README.md`](../../backend/api/README.md). Client stubs are generated into
[`../../sdk/README.md`](../../sdk/README.md). There is no CE-author API here: a CE author generates
against **CF's** contract, not ours
([decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).

Note the agreed request and response above are written as **JSON** for readability; the contract of
record is proto ([decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)),
and translating them into IDL is part of `ioc-scaling-enforcement-proxy-2my.1`.
