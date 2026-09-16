# Spec — The Enforcement contract: Cognition Fabric API tiers and `ioc.cf.enforcement.v1`

Pointer-spec for how the proxy reaches **CF**. The proxy's peer on this contract is the Enforcing
Cognition Fabric APIs; **CF** calls the Cognition Engines behind them
([decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).

> **Normative v1 decision:** [ADR 0033](../decisions/0033-cfn-enforcement-contract-v1.md) is the
> source of truth for the CFN contract. The Enforcement Proxy team owns and defines the contract;
> CFN implements it. The contract is `ioc.cf.enforcement.v1`, with `GetDisposition` and `GetInfo`,
> `ALLOW` / `BLOCK` as the only v1 actions, CE policy denials mapped to CFN `BLOCK` (including CASA
> `DENY`), and the response and error semantics recorded in that ADR.
>
> **Implementation baseline:** CF currently publishes
> `ioc.cf.enforcement.v1` from **`github.com/cisco-eti/ioc-scale-cfn-svc`**, pinned in
> [`../../backend/go.mod`](../../backend/go.mod) at `v0.0.0-20260821165918-6226f5cb3017` (2026-08-21),
> and [`../../backend/pkg/cfenforcement/client.go`](../../backend/pkg/cfenforcement/client.go) calls
> `Enforcement.GetDisposition` against the generated stubs. That published baseline predates the
> additive closure in ADR 0033: it has no `GetInfo`, denial details, or deciding component identity. We
> consume CF's module rather than copying the proto, so **no `ioc.cf.*` proto lives in this tree**.
> Until CF publishes the additive shape, this page distinguishes the normative contract from the
> shipped implementation baseline.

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
| **Enforcing CF APIs** | yes | yes | **yes — v1 allow / block; modify / inject deferred** | **yes** | Detective Investigations enforcement layer, CASA |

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

The proxy submits the mediated item and applies the returned v1 `Disposition` — `allow` or `block`.
`modify` and `inject` remain named for forward compatibility but are forbidden in v1. See
[`enforcement-rules.md`](enforcement-rules.md) for the apply semantics and [decision 0001](../decisions/0001-mediation-and-disposition-at-the-mas-boundary.md)
for why the proxy applies rather than decides.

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
  which renamed it from `ioc.ce.v1`. **Both names are confirmed by the shipped file** — `package
  ioc.cf.enforcement.v1`, `service Enforcement`.
- Core calls:
  - **`GetDisposition`** — submits the mediated item by reference and returns the `Disposition`.
    **Shipped.**
  - **`GetInfo`** — aggregate capability discovery. **Required by ADR 0033 but not yet shipped** in
    CF's current module. It takes an empty request and reports contract version, supported actions,
    and effective supported action classes. It must not expose workspace IDs, mediated content,
    trace IDs, CE topology, checks, or matcher strategies.
- Deliberately **transport-clean**: request and decision messages carry no Envoy types. They are a
  semantic mirror of the proxy's domain types, which is what lets the same contract serve all six
  deployment flavors ([decision 0007](../decisions/0007-deployment-flavors.md)). Since
  [decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md) added a flavor that is not on
  HTTP at all, this is now a hard requirement rather than a stylistic one.
- Admin and filter handling remain proxy-side. **Chain orchestration does not** — it moved to CF with
  [decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md).

## Normative v1 closure

The following is the contract we own and require CFN to implement, as decided by [ADR 0033](../decisions/0033-cfn-enforcement-contract-v1.md).
The published CF module remains the implementation baseline until its additive update lands.

### Request

`GetDisposition` is synchronous, blocking, and reference-only:

```text
extra:   optional map<string,string>; registered keys are governed by ADR 0031
payload:
  mas_id
  source_agent_id
  destination_agent_id
  trace_id
```

`workspace_id` is resolved inside CFN and is not exposed to the proxy. `mediation_item_id` is
deferred. `action_class` and `direction` are derived or resolved server-side and are not v1 request
fields. Transport, item kind, SLIM addressing, and the L9 episode URN travel as registered `extra`
keys under [ADR 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md).

### Response

```proto
message GetDispositionResponse {
  Action action = 1;
  bool modify = 2;
  reserved 3;
  DenialReason denial_reason = 4;
  string reason = 5;
  string deciding_component_identity = 6;

  enum Action {
    ACTION_UNSPECIFIED = 0;
    ACTION_ALLOW = 1;
    ACTION_BLOCK = 2;
    ACTION_MODIFY = 3;
    ACTION_INJECT = 4;
  }
}

enum DenialReason {
  DENIAL_REASON_UNSPECIFIED = 0;
  DENIAL_REASON_DEVIATES_FROM_INTENT = 1;
  DENIAL_REASON_MISSING_CONTEXT = 2;
  DENIAL_REASON_POLICY_VIOLATION = 3;
}
```

A CE policy denial maps to CFN `ACTION_BLOCK`. CASA `DENY` is one concrete CE decision that maps to
`ACTION_BLOCK`. `ACTION_MODIFY` and `ACTION_INJECT` are named enum values for forward compatibility
but MUST NOT be returned in v1. A proxy that receives either action fails explicitly and never
reinterprets it.

In v1, `modify` MUST be `false`. `ACTION_BLOCK` requires a non-unspecified `denial_reason` and a
non-empty `deciding_component_identity`; `ACTION_ALLOW` requires `DENIAL_REASON_UNSPECIFIED` and a
non-empty `deciding_component_identity`. `reason` is an optional diagnostic string and MUST NOT
contain mediated content or credentials. `deciding_component_identity` identifies either the CE
whose verdict CFN selected or the CFN aggregation component when its policy determines the outcome.

### Capability discovery

`GetInfo` takes an empty request and returns aggregate CFN capabilities. Its normative protobuf
shape is:

```proto
service Enforcement {
  rpc GetInfo(GetInfoRequest) returns (GetInfoResponse);
}

message GetInfoRequest {}

message GetInfoResponse {
  uint32 contract_version = 1;
  repeated GetDispositionResponse.Action supported_actions = 2;
  repeated InteractionClass supported_action_classes = 3;
}

enum InteractionClass {
  INTERACTION_CLASS_UNSPECIFIED = 0;
  INTERACTION_CLASS_MCP_TOOL_CALL = 1;
  INTERACTION_CLASS_A2A_DELEGATION = 2;
  INTERACTION_CLASS_AGENT_RESPONSE = 3;
}

```

For v1, `supported_actions` contains only `ALLOW` and `BLOCK`. The action-class field is a typed
enum describing the L9 interaction being enforced, with values
`INTERACTION_CLASS_UNSPECIFIED`, `INTERACTION_CLASS_MCP_TOOL_CALL`,
`INTERACTION_CLASS_A2A_DELEGATION`, and `INTERACTION_CLASS_AGENT_RESPONSE`. The response contains
only the concrete classes for which the CFN endpoint can guarantee a contract-compliant v1
disposition. `REQUEST`/`RESPONSE` direction is independent of this enum.

The response describes CFN's effective endpoint capability under its routing and aggregation policy,
not private CE metadata and not a mechanical intersection or union of CE metadata. CFN may advertise
an interaction class when it can route and aggregate that class into a contract-compliant v1
disposition, including by selecting a suitable subset of CEs. It must not advertise a class it
cannot support under that policy.

`GetInfo` makes no per-CE, per-check, or per-request implementation claim. Checks and matcher
strategies can vary by CE, check, or request, and the proxy does not use them to apply a
disposition; they are therefore outside v1 `GetInfo`. Fields after
`supported_action_classes` remain available for future additive discovery when the proxy has a
contractual use for them. The response must not expose workspace identifiers, mediated content,
trace identifiers, or internal CE topology.

### Timeout and errors

The proxy supplies a configurable end-to-end deadline covering the CFN aggregate and network round
trip. The current proxy default is two seconds, but this is operational configuration rather than a
hardcoded CFN wire-contract constant. CFN propagates and honors the caller deadline. The error
mapping is:

| Condition | gRPC status |
|---|---|
| Deadline expired | `DEADLINE_EXCEEDED` |
| MAS missing or unresolved | `NOT_FOUND` |
| CFN or a required CE unavailable | `UNAVAILABLE` |
| Malformed request or missing identity | `INVALID_ARGUMENT` |
| CFN or upstream contract violation | `INTERNAL` |

These transport errors are not CE denials. The proxy applies its configured failure posture,
with `fail_closed` as the default, and records the degradation trigger.

## Historical published-baseline shape — settled 2026-08-12

The section below preserves the published wire baseline and the original negotiation record. It is
not the normative v1 shape; the closure and required additive changes are in [ADR 0033](../decisions/0033-cfn-enforcement-contract-v1.md)
and the section above.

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
  "extra":   { str: str },   // SHIPPED as map<string,string>, comment "TBD"; registry written 2026-09-15 (0031)
  "payload": {
    "workspace_id":         UUID4,             // NOT SHIPPED — absent from CF's payload
    "mas_id":               UUID4,             // shipped
    "source_agent_id":      str,               // shipped
    "destination_agent_id": str,               // shipped
    "trace_id":             UUID4 | str,       // shipped, comment "UUID or string"
    "mediation_item_id":    UUID7              // proposed — NOT SHIPPED
  }
}
```

**Response:**

```
{
  "action":  "allow" | "block"                  // shipped: ACTION_ALLOW=1, ACTION_BLOCK=2
           | "modify" | "inject",               // SHIPPED as named enum values ACTION_MODIFY=3, ACTION_INJECT=4
  "modify":  bool,                              // shipped
  "content": <reserved>                         // NOT SHIPPED — present only as a commented-out `// reserved 3;`
}
                                                // NOT SHIPPED: no field for the deciding component's identity
```

**Read the annotations above as the current state of the wire, checked 2026-09-04** against the
pinned module named at the top of this page. Two of the proxy's positions landed without further
negotiation — the `extra` envelope's *form* and the named-but-forbidden `MODIFY`/`INJECT` values — and
four asks are absent. The absences are the live conversation with CF, and they are a **different and
more concrete conversation** than the one the rest of this page was written for: not *"agree a field"*
but *"a field CF shipped v1 without."*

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

### Reserved room for `modify` and `inject` *(`-2my.5` — **landed 2026-08-21**, exactly as proposed)*

> **This proposal shipped.** CF's published proto carries `ACTION_MODIFY = 3` and `ACTION_INJECT = 4`
> as **named enum values** with the comments *"deferred but reserved"* — which is precisely the
> position argued below. The one part that did **not** land is the reserved `content` slot: it exists
> only as a commented-out `// reserved 3;`, so the field number is not actually reserved and a later
> `content` addition is not yet protected. That remainder is the whole of what `-2my.5` still owes.
> The argument below is kept because it is the rationale a CE author reading the proto will need.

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

### The `extra` envelope *(`-2my.7` — the form landed 2026-08-21; the **registry follows below**, 2026-09-15)*

> **Resolved 2026-09-15 by [decision 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md).**
> The registry below now exists, so the note that follows is retained as the record of the gap
> rather than a live one. 0031 chose the envelope deliberately over first-class typed fields for
> the transport discriminator and SLIM addressing (`-02j.5`), which makes this registry a
> **precondition of that decision rather than a follow-up to it**.
>
> **Half of this proposal shipped, and it is the wrong half to have landed alone.** CF's published
> proto carries `map<string, string> extra = 1` with the comment *"Extra metadata envelope (TBD)"* —
> the generic map, exactly as proposed. **The key registry does not exist.** So the envelope is on the
> wire in precisely the state the paragraph below calls *"unspecified rather than flexible"*, and the
> known risk it names — a generic map becoming an untyped side channel each CE reads differently — is
> now live rather than hypothetical. The three registry items are unchanged and are the whole of what
> `-2my.7` still owes; **all three are writable in this repository without CF's agreement**, which
> makes them startable work rather than a negotiation.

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

Those three now exist, and they are the table below.

#### The key registry

**Where it lives and who owns it:** this file, in this repository, changed by pull request.
**Who may allocate a key:** allocation is a pull request against this table. **An unregistered key is
a defect** — a proxy that sends one and a CE that allocates one unilaterally are both wrong.
**How a CE must treat an unknown key:** a CE **MUST ignore** an unrecognised key. It may not infer
meaning from one, and it must not fail the item because of one. That rule is what makes this table
additive rather than a version both sides must move in lockstep.

Two constraints on values, both from
[decision 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md):

- **Addressing and provenance, never content.** [Decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)
  settled that the submit is reference-only and CF resolves content from what it has already ingested.
  A key whose value carries a message body, tool arguments, or any part of the payload is a defect,
  not an extension. **`extra` is not a loophole in 0011.**
- **A flat string with a stated grammar.** Nesting a JSON document inside a value is forbidden: it
  re-creates the untyped side channel one level down, where this table cannot see it.

| Key | Owner | Meaning | Value grammar | Status |
|---|---|---|---|---|
| `ioc.transport` | Enforcement Proxy | Which transport the mediated item arrived on. **Required on every submit, from every flavor** — a discriminator sent only when it is `slim` does not discriminate, because a CE cannot then tell HTTP from a SLIM adapter that forgot it | `http` \| `slim` | Allocated — 0031 |
| `ioc.item.kind` | Enforcement Proxy | Whether the item is an agent-to-agent message or a tool call — the distinction the HTTP-shaped payload cannot express | `l9_message` \| `tool_call` | Allocated — 0031 |
| `ioc.slim.source` | Enforcement Proxy | Source SLIM name triple | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.destination` | Enforcement Proxy | Destination SLIM name triple **as addressed by the caller** — the governed name, not the AgentBridge's own. A CE reasoning about reach needs to know who the caller meant to talk to, not that the relay answered | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.session_id` | Enforcement Proxy | Identity of the terminated caller-side SLIM session | opaque string | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.channel` | Enforcement Proxy | Group channel name, for group traffic | `<org>/<namespace>/<channel>` | Allocated — 0031; **not populated in December** — the bar is point-to-point and SLIMRPC only (`-02j.2`) |
| `ioc.l9.episode_urn` | Enforcement Proxy | The L9 `message.episode` URN, the correlation key an episode-reasoning CE needs | L9 episode URN | Allocated — 0031; present where the payload is L9 |

**When typed fields arrive, these rows migrate.** 0031 keeps first-class fields as the target and
turns them into a change request against CF's published `v1` rather than a blocker. If CF extends
`v1` or opens a `v2`, each key moves to a field and its row here becomes *superseded by field N*. The
migration is mechanical precisely because every grammar above is stated.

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

## Historical gap list before ADR 0033

**Superseded by ADR 0033 on 2026-09-14.** This section records the state before the Enforcement Proxy
team closed the v1 decisions. Keep it as historical context only; it is not an active list of
unresolved contract choices.

| Item | Bead | State against the shipped proto |
|---|---|---|
| Named-but-forbidden `MODIFY` / `INJECT` | `-2my.5` | **Landed** as proposed. Only the reserved `content` slot remains (commented out, so not reserved) |
| The `extra` envelope's *form* | `-2my.7` | **Landed** as `map<string,string>` |
| The `extra` **key registry** | `-2my.7` | **Written 2026-09-15** by [0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) — see the table above. Closes the bead |
| `workspace_id` | `-2ex` | **Absent** from the shipped payload, despite being agreed 2026-08-12 |
| `mediation_item_id` | `-2my.3` | **Absent** |
| Deciding CE's identity | `-2my.1` | **Absent** — the response is `{action, modify}` |
| Transport discriminator + SLIM addressing | `-02j.5` | **Absent from the payload**, and now **carried as registered `extra` keys** by [0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md). Typed fields stay the target as a change request |
| `GetInfo` | `-4t7` | **No such RPC.** The question is now whether to ask for one |
| Ingestion ordering (CF buffers server-side) | `-2my.4` | **Not expressible in the proto** — a server-side behaviour, so still a conversation |
| The timeout value | `-2my.6` | **Not a proto field** — still a number owed by CF |

**The shape of the conversation has changed more than its content.** Five of these are now *"CF
shipped v1 without a field we asked for"* rather than *"CF has not yet answered"* — which is a
concrete change request against an existing artifact, and a materially more urgent one, because
adding a field to a published `v1` is a compatibility question rather than a drafting one. Detail on
each follows.

- **CF agreement on `mediation_item_id`.** The proxy has selected the proposed key above, but CF
  must agree that it identifies the exact submitted item before `GetDisposition` uses it. That
  review is the remaining acceptance condition for `-2my.3`. **It is absent from the shipped
  payload**, so this is now a request to extend `v1`.
- **CF agreement on the ingestion ordering.** The proxy's position is *CF buffers and waits
  server-side* (above). It is the option that asks the most of CF and the one most likely to be
  declined; the fallback and its consequence for the fail-closed default are recorded with it.
  `-2my.4`.
- ~~**CF agreement on the reserved room for `modify` and `inject`.**~~ **Landed 2026-08-21.** The
  proxy's position — *named enum values, forbidden on the wire in `v1`* — is what CF shipped. What
  remains of `-2my.5` is only the **reserved `content` slot**, which is a commented-out `// reserved
  3;` and therefore not reserved: a later `content` addition can still collide. The deferred
  semantics — replacement versus patch, attribution for an injected message — stay with `-2my.8`.
- **The deciding component's identity has no field**, and now has none in a *published* contract. The agreed response is `{action, modify}`, but
  [decision 0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md) requires the
  audit record to answer "why did this happen?" with *"either a CE identity and a disposition, or an
  explicit degradation event"*, [`request-log.md`](request-log.md) has a **Deciding CE** column, and the
  console renders it. Since
  [decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) leaves
  the proxy no CE-side visibility at all, CF must return it. **Required field on `-2my.1`.**
- **`GetInfo` does not exist.** CF's `Enforcement` service ships one RPC. The prior question — what
  its *aggregate* semantics would be across the CEs behind CF, rather than one CE's disposition kinds
  (0014) — is unchanged but is now conditional on a prior one: **do we ask CF for the RPC at all?**
  `-4t7` is re-pointed accordingly.
- ~~**The `extra` envelope's key registry**~~ — **written 2026-09-15**, and it was the one item on this
  list that nothing external gated. All three owed pieces now exist above: where it lives, who may
  allocate a key, and the MUST-ignore rule for an unrecognised one.
  [Decision 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) made it a
  **precondition rather than a follow-up**, by routing the transport discriminator and SLIM addressing
  through the envelope. Closes `-2my.7`.
- **Transport discriminator and SLIM addressing** (`ioc-scaling-enforcement-proxy-02j.5`) — **settled
  2026-09-15 on the envelope, not on the payload.** The published payload is still HTTP-shaped — two
  agent IDs and a trace ID — with no way to tell an HTTP mediation from a SLIM one, no room for name
  triples or session identity, and no field distinguishing a tool call from an agent-to-agent message.
  [Decision 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) carries all
  four as **registered `extra` keys** rather than waiting on a change to a contract CF has already
  published; first-class fields remain the target and become a change request. This unblocks `-02j.1`
  and removes one of `-2my.1`'s blockers. See [`slim-mediation.md`](slim-mediation.md).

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
`ioc-scaling-enforcement-proxy-2my.1`. **Satisfied by the shipped proto, by construction:** the
reference-only payload carries no context field at all, so there is nothing a proxy could be required
to fill, and CF resolves content and attaches trajectory server-side. The *"MUST NOT be required to
fill it"* half is met; the *"reserve room for it"* half is moot while the submit stays reference-only.

This contract is implemented **six times** — sidecar+Envoy, eBPF, Cilium, the container supervisor,
the interceptor SDK, and the AgentBridge — so a change to it is sixfold rework.
Tracked as `ioc-scaling-enforcement-proxy-2my`. *Read "so specifying it late means sixfold rework"
here until 2026-09-04: the contract is no longer late, it is published, and the multiplier now applies
to **amendments** rather than to the initial drafting. That is the argument for raising the four
absent fields **before** adapters are written against `v1`, not after.*

## Where it lives

**Corrected 2026-09-04.** This section read *"The proto and generated client live with the backend API
surface."* They do not, and the distinction is what let a shipped contract read as unwritten:

- **`ioc.cf.enforcement.v1` is CF's file, consumed from CF's pinned module** —
  `github.com/cisco-eti/ioc-scale-cfn-svc`, pinned in [`../../backend/go.mod`](../../backend/go.mod),
  per [`../../backend/pkg/README.md`](../../backend/pkg/README.md) ("CF stubs are consumed from CF's
  pinned module rather than copied"). **No `ioc.cf.*` proto is committed in this repository.**
- What *does* live under [`../../backend/api/`](../../backend/api/README.md) is **our own**
  `ioc.proxy.v1` — the audit surface — plus a reserved, unimplemented `EnforcementService` stub that
  is not registered by any binary.
- The client that calls CF is
  [`../../backend/pkg/cfenforcement`](../../backend/pkg/cfenforcement/client.go).

There is no CE-author API here: a CE author generates against **CF's** contract, not ours
([decision 0015](../decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)) —
which is the same module named above.

Note the agreed request and response above are written as **JSON** for readability; the contract of
record is proto ([decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)).
*Read "and translating them into IDL is part of `-2my.1`" here until 2026-09-04 — CF did that
translation. `-2my.1` is re-scoped to reconciling this page against the published file and raising the
gaps above.*
