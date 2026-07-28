# Spec — Cognition Engine gRPC Contract (`ioc.ce.v1`)

Pointer-spec for the Cognition Engine (CE) contract. A CE is the policy extension point the
proxy consults for allow/deny decisions beyond the simple local rule. Derived from the
legacy `ioc-proxy` `docs/ce-grpc-contract.md`; the byte-level contract is committed with the
proto sources when the API lands.

## What a CE is

A **standalone gRPC service** the proxy dials — not code running inside the proxy. See
[decision 0004](../decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md) for
why (isolation, polyglot, independent release).

## Contract at a glance

- Versioned proto package **`ioc.ce.v1`**, committed so every CE can generate/vendor the
  same contract.
- Core calls:
  - **`Evaluate`** — the allow/deny decision for a request.
  - **`GetInfo`** — capability/metadata (including any optional plugin contributors).
- Deliberately **transport-clean**: request/decision/response messages carry no Envoy types;
  they are a semantic mirror of the proxy's domain types, not a byte-for-byte copy.
- Chain orchestration, admin, and filter handling remain proxy-side; the CE only answers the
  contract.

## Where it lives

The proto and generated adapter live with the backend API surface — see
[`../../backend/api/README.md`](../../backend/api/README.md) and the public author API in
[`../../backend/pkg/README.md`](../../backend/pkg/README.md).
