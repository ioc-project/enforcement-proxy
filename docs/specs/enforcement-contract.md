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
`trace_id`. `mediation_item_id` and the transport context below are **proposed extensions under
review**; they must not be read as accepted CF contract fields until CF confirms them.

```
{
  "extra":   TBD,          // headers / metadata envelope
  "payload": {
    "workspace_id":         UUID4,
    "mas_id":               UUID4,
    "source_agent_id":      str,
    "destination_agent_id": str,
    "trace_id":             UUID4 | str,
    "mediation_item_id":    UUID7,          // proposed
    "transport":            "http" | "slim", // proposed
    "slim": {               // proposed; present iff transport == "slim"
      "source": {
        "organization":     str,
        "namespace":        str,
        "application":      str
      },
      "destination": {
        "organization":     str,
        "namespace":        str,
        "application":      str
      },
      "session_id":         str,
      "channel_name":       str | null
    },
    "l9": {                 // proposed; present when the payload is an L9 message
      "episode_urn":        str
    }
  }
}
```

**Response:**

```
{
  "action": "allow" | "block",   // "modify" TBD
  "modify": bool                 // optional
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
holding open. The Enforcement Proxy's chosen proposal is to add a transport-neutral
**`mediation_item_id`** for every mediated item. If CF agrees, the mediating component would mint it
**once**, after identifying the complete item, and use that same value in both the blocking
`GetDisposition` request and the corresponding `TraceItem` sent to CF ingestion.

- The proposed `mediation_item_id` is an opaque, globally unique **UUIDv7**. It is not derived from an HTTP
  request ID, SLIM session ID, L9 episode, trace ID, or payload content. A retry for the same
  mediated item reuses its ID; a different item receives a new one.
- CF would need to index the ingested item by this value and resolve the reference in
  `GetDisposition` against it. That is the acceptance condition, not an implemented behavior.
- `trace_id` and `span_id` remain tracing correlation: they answer *which trace and operation* the
  item belongs to. `l9.episode_urn`, when present, answers *which L9 episode*. Neither replaces
  `mediation_item_id`.
- The rule applies identically to HTTP and SLIM. In particular, a SLIM session or group channel can
  contain several mediated messages, so neither `session_id` nor `channel_name` is an item key.

If accepted, this would remove ambiguity in a multi-span turn without making the Enforcement
contract depend on a particular tracing implementation or transport. It would **not** solve the
separate ingestion-order problem: CF would still need the `TraceItem` indexed before it could resolve
a reference-only submit (`-2my.4`).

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

### Transport context *(proposed input to `-2my.1`; requires CF acceptance)*

The proposal for `-2my.1` is to model the JSON above as a **transport discriminator plus typed
transport context**, not as HTTP-shaped strings with SLIM data packed into them. These are proposed
contract rules, pending CF acceptance:

- `transport` is a closed, versioned enum with at least `HTTP` and `SLIM` (and an
  `UNSPECIFIED` zero value rejected by `GetDisposition`). It lets CF and a CE distinguish the
  mediation boundary without inferring it from an address or header.
- For `SLIM`, `slim.source` and `slim.destination` are separate `SlimName` messages, each with
  `organization`, `namespace`, and `application`. They are SLIM routing identities; they do not
  replace `source_agent_id` or `destination_agent_id`, which remain the workload's semantic agent
  identities.
- `slim.session_id` identifies the terminated SLIM session. `slim.channel_name` is set for group
  traffic and omitted for point-to-point or SLIMRPC traffic. A group-capable field belongs in the
  first contract even though group-channel mediation is deferred past the December prototype.
- `l9.episode_urn` is present only for an L9 payload. It is the L9 `message.episode` URN, not a
  substitute for `trace_id`: the trace ID correlates hops, while the episode URN lets a CE reason
  about the governed L9 episode across those hops.
- `SLIM` requires a complete `slim` context; `HTTP` must not carry one. Future transports add a
  new enum value and typed context rather than reusing a SLIM or HTTP field.

This is the contract-level form of the SLIM endpoint's addressing requirements in
[`slim-mediation.md`](slim-mediation.md). It is intentionally included before any of the six
implementations generate clients, avoiding a later wire change across every flavor.

## Still open after 0011

- **CF acceptance and indexing of `mediation_item_id`.** The proposed key above removes the
  contract ambiguity, but CF must confirm that it indexes the ingested item by this value before
  `GetDisposition` resolves a reference. That review is the remaining acceptance condition for
  `-2my.3`.
- **The ingestion race, now on the critical path.** A reference-only submit on a blocking call
  requires the content to have reached CF ingestion *first*, while
  [`enforcement-rules.md`](enforcement-rules.md) step 5 makes the trace emit asynchronous and forbids
  it from gating the apply. One of the two has to give, or CF must define what a CE returns when the
  reference does not resolve yet.
- **Reserved room for `modify` and `inject`.** Both are **deferred out of the initial delivery**
  ([decision 0013](../decisions/0013-allow-block-first-modify-and-inject-deferred.md)), so their
  semantics — replacement versus patch, attribution for an injected message — are deferred too. What
  is **not** deferred is reserving the action-enum values and a content slot in the response, so that
  adding them later is not a breaking change across six implementations. `-2my.5`.
- **The deciding CE's identity has no field.** The agreed response is `{action, modify}`, but
  [decision 0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md) requires the
  audit record to answer "why did this happen?" with *"either a CE identity and a disposition, or an
  explicit degradation event"*, [`request-log.md`](request-log.md) has a **Deciding CE** column, and the
  console renders it. Since
  [decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) leaves
  the proxy no CE-side visibility at all, CF must return it. **Required field on `-2my.1`.**
- **`GetInfo`'s aggregate semantics.** It has to describe CF's combined enforcement capability across
  the CEs behind it, not a single CE's disposition kinds. A question for CF (0014).
- **The `extra` envelope** — headers and metadata — is unspecified.
- **The fail-open versus fail-closed default** when CF is unreachable, the timeout expires, or the
  reference does not resolve. [Decision 0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md)
  settled that the proxy never decides, which constrains the *shape* of the answer — a static,
  deployment-configured, item-blind posture, recorded as applied *without* a disposition — but the
  value itself is still open.
- **Payload-kind classification.** The contract now distinguishes its mediation **transport** and
  carries SLIM addressing (`ioc-scaling-enforcement-proxy-02j.5`), but it still needs an explicit
  classification for a tool call versus an agent-to-agent message. That is separate from transport:
  either kind can ride over HTTP or SLIM. See [`slim-mediation.md`](slim-mediation.md).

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
