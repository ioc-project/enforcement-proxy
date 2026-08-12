# Spec — The Enforcement contract: Cognition Fabric API tiers and `ioc.ce.v1`

Pointer-spec for how the proxy reaches a Cognition Engine. The byte-level contract is committed with
the proto sources when the API lands.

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

A **standalone gRPC service**, not code running inside the proxy. See
[decision 0004](../decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md) for why
(isolation, polyglot, independent release).

## `ioc.ce.v1` at a glance

The wire form beneath the Enforcing tier:

- Versioned proto package **`ioc.ce.v1`**, committed so every CE can generate or vendor the same
  contract.
- Core calls:
  - **`Evaluate`** — returns the decision that becomes the `Disposition`.
  - **`GetInfo`** — capability and metadata, including which disposition kinds a CE can produce.
- Deliberately **transport-clean**: request and decision messages carry no Envoy types. They are a
  semantic mirror of the proxy's domain types, which is what lets the same contract serve all six
  deployment flavors ([decision 0007](../decisions/0007-deployment-flavors.md)). Since
  [decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md) added a flavor that is not on
  HTTP at all, this is now a hard requirement rather than a stylistic one.
- Chain orchestration, admin, and filter handling remain proxy-side; the CE only answers the
  contract.

## The agreed shape — settled 2026-08-12 with the CF team lead

The load-bearing question — **does the submit carry content, or a reference to content?** — is
answered: **a reference.** The call is **proto, not REST** (one IDL across the teams), and
**blocking** — the proxy submits and waits on the live path. Recorded as
[decision 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md),
which closes `ioc-scaling-enforcement-proxy-2my.2`.

**Request:**

```
{
  "extra":   TBD,          // headers / metadata envelope
  "payload": {
    "workspace_id":         UUID4,
    "mas_id":               UUID4,
    "source_agent_id":      str,
    "destination_agent_id": str,
    "trace_id":             UUID4 | str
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

**Timeout: TBD, and derived from the CASA CE** — the budget is whatever the slowest in-scope CE can
answer within (`ioc-scaling-enforcement-proxy-bpj`).

The `/disposition` name heard in discussion is spec vocabulary, not a second HTTP surface: the wire
form stays gRPC `ioc.ce.v1` `Evaluate` returning a `Disposition`.

## Still open after 0011

- **Item-level correlation.** `trace_id` names a trace; the proxy blocks on **one** message or tool
  call within it. Without a `span_id`, a message identifier, or the L9 `message.episode` URN, the
  reference identifies a conversation rather than the item awaiting a verdict.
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
- **The `extra` envelope** — headers and metadata — is unspecified.
- **The fail-open versus fail-closed default** when CF is unreachable, the timeout expires, or the
  reference does not resolve. [Decision 0012](../decisions/0012-the-proxy-only-applies-it-never-decides-locally.md)
  settled that the proxy never decides, which constrains the *shape* of the answer — a static,
  deployment-configured, item-blind posture, recorded as applied *without* a disposition — but the
  value itself is still open.
- **Transport discriminator and SLIM addressing** (`ioc-scaling-enforcement-proxy-02j.5`). The agreed
  payload is HTTP-shaped — two agent IDs and a trace ID — with no way to tell an HTTP mediation from
  a SLIM one, no room for name triples or session identity, and no field distinguishing a tool call
  from an agent-to-agent message. See [`slim-mediation.md`](slim-mediation.md).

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

The proto and generated adapter live with the backend API surface — see
[`../../backend/api/README.md`](../../backend/api/README.md) and the public author API in
[`../../backend/pkg/README.md`](../../backend/pkg/README.md). Client stubs are generated into
[`../../sdk/README.md`](../../sdk/README.md).
