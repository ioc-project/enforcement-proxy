# 0030 — Go is the data-plane language; Rust is an Envoy-hosted extension

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-09-10. **Supersedes [0027](0027-the-agentbridge-runs-natively-in-rust.md)
and [0028](0028-rust-is-the-data-plane-language.md) on the data-plane language boundary.** It
retains the component structure in
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md), the six-flavor set,
the coverage boundaries, the two CF contracts, and the delivery scope. **It extends
[0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md):** the journal remains an
asynchronous RPC to the Go-owned controller and is the evidence boundary for every data-plane
implementation.

**Current packaging clarification — 2026-11-18:** [0047](0047-cfn-only-audit-without-proxy-persistence.md)
amends the journal/component packaging described below: adapters share the Go core in process
and deliver audit records directly to CFN. There is no dedicated mediation-core service,
proxy database or BFF. The Go mediation and Rust Envoy-extension decision remains in force;
[0041](0041-shadi-sender-verifier-replaces-slim-relay.md) separately selects Rust sender hosts
for SHADi transport around the Go authorization service.

## Context

The repository has a working Go data plane. The Envoy adapter builds as a Go C shared library,
loads through `envoy.filters.http.golang`, buffers configured HTTP requests, calls CF for a
`Disposition`, applies the result, and sends final audit evidence over the bounded asynchronous
journal. The Compose runtime exercises that path end to end, including controller unavailability.
The journal is implemented as a bounded FIFO worker: it calls `AppendAuditRecord`, treats
`AlreadyExists` as delivered, uses a per-RPC timeout and bounded exponential backoff, and counts
delivery failures, drops, and queue depth. It never gates the applied disposition.

The intended Envoy integration inserts a Go filter before the router for inbound and outbound
traffic. `envoy.filters.http.golang` loads the shared library, while the `StringValue` JSON carries
the sidecar spec path and direction. Its route table remains deployment-supplied and explicit;
invalid filter configuration returns a local `503` rather than permitting unmediated traffic. How
the library, configuration, and filters are installed is deliberately outside this ADR.

The only implemented Rust behavior is a small `proxy-wasm` extension that adds a missing
`traceparent` header during Envoy's AUTHN phase. It does not buffer a request, call CF, apply a
`Disposition`, or write an audit record. The repository contains the Rust `wasm/src/lib.rs` traceparent extension, its Dockerfile,
Compose installation and an opt-in composition E2E driver. It has no Rust mediation implementation.
This implementation-status correction was recorded on 2026-09-17; it does not assert a new live run.

Proxy-Wasm does not replace Envoy. Envoy hosts the module and mediates the module's access to the
request, hostcalls, and configured clusters. The Rust SDK exposes asynchronous gRPC callouts,
request resume, and local responses, so it may support a mediation plugin in the future. That is a
different implementation with unproven buffering, lifecycle, timeout, failure-posture, and audit
semantics. It must not displace the working Go filter by assertion.

The available SLIM/SHADI repository does not establish a Rust data plane either. It is a Python
gateway POC using SLIM Python bindings, private UDS worker sockets, local route allowlists, SQLite,
and an aggregator outside this project's CF and audit contracts. SHADI's PID 1 supplies containment
to workers; it is not this project's supervisor mediation adapter. The POC shows a possible SLIM
integration shape, not a host for the shared mediation core.

The Go SLIM bindings remain a viable implementation route for the AgentBridge. [0027](0027-the-agentbridge-runs-natively-in-rust.md)
records the real costs of that route: cgo, platform-specific native libraries, blocking calls across
the binding, and explicit destruction of generated values. This decision accepts those costs to keep
one mediation core and one data-plane language. It does not claim that the AgentBridge or supervisor
already exists in Go.

## Decision

**Go is the data-plane language.** The shared mediation core and each of its named adapters use Go:

- the **Envoy filter adapter** remains the Go HTTP filter that the current runtime proves;
- the **AgentBridge** will use Go and the SLIM bindings when its CF-mediated relay is implemented;
- the **supervisor adapter** will use Go when its transparent mediation mechanism and `block` form
  are specified and implemented.

The controller, operator, audit BFF, `ioc.proxy.v1` service, and Postgres schema remain Go-owned.
The journal keeps crossing from the data plane to the controller through [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)'s bounded asynchronous gRPC path. No adapter opens a
database connection.

**Rust Proxy-Wasm is part of the Envoy flavor. Envoy remains the proxy.** Its implemented initial
responsibility is `traceparent` propagation. It coexists with the Go filter, which mediates traffic,
and does not decide policy, call CF for a disposition, or own audit evidence. This is an adopted
composition, not an optional replacement for the Envoy flavor.

**Both Envoy and the SLIM AgentBridge remain deployment flavors.** The Envoy flavor combines the Go
mediation filter with the Rust Proxy-Wasm extension; the AgentBridge uses the same Go mediation core
with the SLIM bindings. Neither flavor replaces the other.

**The Envoy integration uses the following contract.** The Go filter must:

1. build and load as a Go C shared library through `envoy.filters.http.golang`;
2. run before `envoy.filters.http.router` for both inbound and outbound traffic; and
3. receive `library_id`, `library_path`, and `plugin_name` through the Go filter configuration, and
   receive only the sidecar spec path and direction in the `StringValue` plugin configuration,
   mediating only explicitly configured routes.

The Rust traceparent module is configured independently at Envoy's `AUTHN` phase. **Implementation
clarification — 2026-09-17:** its source, Compose installer and E2E driver now exist; existence is
not evidence that the live composed path passed. The Go library and Wasm module must be built and tested against the chosen
Envoy version. The mechanism that installs or orchestrates these artifacts is intentionally not
decided here. This project retains its own CF disposition and audit-journal contracts.

A future Rust Proxy-Wasm mediation module remains hosted by Envoy; it never replaces Envoy. It is
not part of the current delivery and requires a separate decision before it takes any mediation
responsibility from the Go filter, after a feasibility spike demonstrates all of the following
against the chosen Envoy version:

1. bounded request buffering and truncation;
2. asynchronous gRPC `GetDisposition` with per-request correlation, timeout, pause, and resume;
3. the configured failure posture: local `403` for a policy block or a fail-closed CF failure, and
   continuation only for an explicitly configured fail-open CF failure;
4. cancellation and teardown behavior that cannot resume or reply to a destroyed stream;
5. the existing journal semantics: asynchronous bounded FIFO delivery to `AppendAuditRecord`,
   idempotent handling of `AlreadyExists`, per-RPC timeout, bounded retry/backoff, permanent-error
   handling, and counted delivery failures, drops, and queue depth; and
6. equivalent allow, block, failure-posture, and audit E2E tests.

Until that proof and decision land, the Go Envoy adapter is the supported mediation path. Proxy-Wasm
remains an Envoy-hosted extension, not a substitute for Envoy or an independent data plane.

**The Envoy-flavor implementation is complete when all of the following are demonstrated:**

1. the Go filter is configured for both inbound and outbound explicitly declared routes;
2. the Rust `traceparent` Proxy-Wasm artifact is loaded alongside that filter; and
3. E2E coverage proves `allow`, `block`, fail-closed CF failure, final journal evidence, and
   `traceparent` propagation in the composed path.

## Consequences

- The working Go Envoy filter, Compose runtime, Dockerfiles, and tests are retained as the
  implementation of record. They are not a temporary bridge to an unproven Rust host.
- The artifact-installation and orchestration mechanism is not selected by this ADR. It must make
  the Go filter and its configuration available to Envoy without changing the stated ABI, filter
  placement, or route-selection contract.
- [0028](0028-rust-is-the-data-plane-language.md)'s unresolved Rust Envoy-host question closes for
  the current delivery. The repository need not select a dynamic module or native Envoy extension.
- [0027](0027-the-agentbridge-runs-natively-in-rust.md)'s native-Rust choice is reversed. The
  AgentBridge implementation must price and contain the Go binding costs stated above, including
  cgo build and runtime lifecycle handling.
- The Python SLIM/SHADI gateway stays a useful reference for transport topology and containment. It
  must not be reused as the CF mediation core because its local policy, SQLite spool, and aggregator
  contract differ from this project's `GetDisposition` and `AppendAuditRecord` contracts.
- The one-core rule in [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) now
  means one Go core. A future Rust Wasm mediation implementation is an intentional second
  implementation and needs the equivalence proof above before adoption.
- The Rust `traceparent` plugin and the Go filter have separate responsibilities and coexist in the
  Envoy filter chain. A versioned run of the composed-path tests is required before claiming that
  integration verified.
- This decision changes no CF contract, `Disposition` semantics, fail-closed policy, audit-record
  schema ownership, flavor count, or stated coverage boundary.
