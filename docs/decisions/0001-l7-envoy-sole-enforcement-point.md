# 0001 — L7 Envoy filter/proxy is the sole allow/block decision point

**Status:** Accepted

## Context

The proxy must be able to synchronously stop an in-scope request before it reaches its
upstream. Several interception layers are available (L7 proxy, eBPF, Wasm), and mixing
enforcement across them would make the decision path ambiguous and hard to audit.

## Decision

Use an **L7 Envoy HTTP filter/proxy** as the single allow/block decision point for the
initial release. A block is enforced by returning an Envoy **local `403`** reply instead of
forwarding to the upstream. No other layer makes the enforcement decision.

## Consequences

- The enforcement path is single and auditable: one place decides, one place denies.
- Blocked requests provably never reach their intended upstream.
- Enforcement is HTTP/L7-scoped for now; TLS, `CONNECT`, and non-HTTP protocols need
  explicit design (see the [charter](../charter.md) non-goals).
- eBPF and Wasm are kept for correlation only — see
  [0002](0002-ebpf-and-wasm-are-correlation-only.md).
