# 0028 — Rust is the data-plane language; Go is the control plane and the BFF

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** **Superseded by [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)**
2026-09-10 on the data-plane language boundary. [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)
remains accepted and unchanged. This file remains the record of the Rust option and its costs.
**Previously accepted — 2026-09-07. Companion to
[0027](0027-the-agentbridge-runs-natively-in-rust.md)**, which chooses the AgentBridge's runtime;
this ADR draws the boundary for every *other* data-path component, and the two must be read
together. **Settles a language question [0007](0007-deployment-flavors.md) never took** — the
container supervisor's data plane — and gives
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md)'s component set a host.
Gives `-8pu` its final answer bar one. Amends 0007 and 0021 in place. **Requires
[0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)**, which is a precondition rather
than a companion. Does **not** change the six-flavor set, any December bar, any coverage boundary,
or either CF contract.

## Context

`-02j.3` asks only about the AgentBridge. But it is not the only data-plane component whose language
is unsettled, and answering it alone would leave the project in a worse state than before.

**No ADR ever decided the container supervisor's data-plane language.** `CLAUDE.md` carries
*"the supervisor mediates using the standalone Go proxy data plane"* in its retired-claims list
precisely because it was **never a decision** — corrected 2026-08-31, when
[0007](0007-deployment-flavors.md)'s consequence bullet on the *"standalone Go proxy data plane"*
was annotated in place: the language *"was never decided"*, the supervisor's observation prototype is
**Rust**, and the runtime question was pointed at `-02j.3`. What survived was the structural claim —
the supervisor packages the same mediation core as an entrypoint rather than a sidecar.

That matters because the argument standing against a native-Rust AgentBridge was that it *"forks the
mediation core"* ([0010](0010-slim-mediation-endpoint-flavor.md)), and `-02j.3`'s own framing called
native Rust's cost *"a second mediation core, which is exactly what `-8pu` warns against."* **Both
assume the rest of the data path is Go, and nothing establishes that.** `-02j.3`'s 2026-08-31
re-cost said as much: the second-core argument *"assumed the supervisor core is Go — it is not."*

So the real question is not *what language is the AgentBridge* but *where does the language boundary
run*. Left unstated, the answer would arrive by accident: a Rust AgentBridge, an undecided
supervisor, and a Go Envoy filter — **three hosts for one core**, which is a worse outcome than
either language chosen deliberately.

[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) makes the boundary drawable.
If the mediation adapter is the only per-flavor component and everything beneath it is shared, then
there is exactly one core to place, and the components off the data path — the control plane, the
audit BFF, the UI — are separable from it by construction rather than by convention.

## Decision

**The boundary runs at the data path, not at the flavor.**

- **Rust** — the **mediation core**, and all three named mediation adapters from
  [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md): the **AgentBridge**, the
  **supervisor adapter**, and the **Envoy filter adapter**.
- **Go** — the **control plane and operator** (`-9xf`), the **audit BFF** and its `ioc.proxy.v1`
  surface, and **ownership of the Postgres schema and its migrations**.
- **TypeScript** — the **explorer UI** (`-3sm`), unchanged.
- **The journal crosses the boundary as an RPC, not as a shared database driver.** See
  [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md). It is a **precondition** of this
  decision rather than an option beside it: without it, a Rust data path needs its own Postgres
  driver and becomes a second owner of a schema Go already owns.

**The supervisor's data-plane language is therefore Rust**, closing the question 0007 left open in
its 2026-08-31 annotation.

**This ADR places components. It does not rescope them.** Every December bar, every coverage
boundary, the six-flavor count, the five-adapter-slot accounting, and both CF contracts are
untouched.

## Consequences

- **`-8pu` is satisfied by *one* core rather than reinterpreted**, which is a stronger outcome than
  [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) achieved alone: 0021
  established that duplication has only one place to occur, and this ADR establishes that the place
  beneath it has only one host. One question remains, below — until it lands, `-8pu` stays open.
- **The Envoy filter adapter's host is this decision's one real gap, and it lands on the primary
  production substrate.** PR #300 binds Envoy's **Go** HTTP filter ABI in
  `backend/cmd/ioc-sidecar-core` under a `//go:build envoy` tag. The Rust-side candidates are
  `proxy-wasm` (sandboxed, with constrained I/O — questionable for a *blocking* gRPC submit on the
  live path), an Envoy dynamic module, or a native extension requiring an Envoy build. **None is
  established here.** Filed as its own bead, deliberately not folded into `-8pu`, because it is a
  concrete integration question rather than an abstraction risk. Note that `wasm/` is already Rust
  for the `traceparent` injector — so a proxy-wasm path is not foreign to this repository — but the
  injector performs no blocking submit, so it is not evidence that the path works for mediation.
- **`df5.2` inherits a settled language, and `-x8v` loses a variable without being answered.**
  `-x8v` asks what the supervisor's `block` form is, and records that the docs give two incompatible
  mechanisms — a refused listener, or a 403-analogue via a standalone proxy. This ADR settles the
  *language* and does **not** settle the *form*. `-x8v` stays open, one variable smaller.
- **PR #300 is superseded, deliberately and on the record.** Roughly 2,200 reviewed lines: the Envoy
  ABI binding, the mediation core, the sidecar route table and config, and a working compose
  runtime. Per this repository's *retire, don't delete* convention this is recorded as a decision
  with its reason, so the Envoy work is recoverable if the boundary is ever redrawn. **The compose
  runtime, the Dockerfiles and the runner script are language-independent and should be kept
  regardless** — they are the fastest route to an end-to-end local demo and nothing here obsoletes
  them.
- **CI grows a Rust lane, and `-ukb` is re-shaped before it is written rather than after.** `-ukb`
  (P1: no CI workflow runs `go build`, `go test` or `go vet` at all, and the only PR gate is
  path-filtered to docs and beads) was scoped as a Go workflow. It now needs a Rust toolchain, a
  `cargo build`/`cargo test`/`cargo clippy` lane, and the Go lane for the surviving control plane and
  BFF. Cheaper to write once.
- **`-02j.7` and `-02j.8` get cheaper for the same reason 0027 records**, and for one more: with the
  whole data path in Rust, hosting `shadi_sandbox` in-process is a property of the architecture
  rather than a special case for one flavor.
- **The interceptor SDK is unaffected.** [0007](0007-deployment-flavors.md) already prices it per
  language and Python first, and it is cooperative and in-process by construction, so it was never
  going to share the core's host. [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)
  gives it the same journal as everything else, which is a small gain.
- **Against this decision, stated fairly, because it is a real trade.** It discards working reviewed
  code. It requires Rust review capacity the team may not have. And it moves the **primary
  production substrate's** adapter onto an unproven integration path while the lead flavor moves onto
  a proven one — which is the mirror image of the concentration
  [0023](0023-the-agentbridge-is-the-default-flavor.md) accepted. Whoever owns the December date
  (`-j5d`) should read the Envoy consequence above before accepting this, and the honest fallback if
  that path proves unworkable is a Go Envoy adapter over
  [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)'s journal RPC — two adapters, two
  languages, one contract, and `-8pu` reopened as a known cost rather than a surprise.
