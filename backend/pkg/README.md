# backend/pkg/

Public / reusable packages — the parts other services and CE authors may import.

> **Status:** `cfenforcement` and `db` are implemented. CF stubs are consumed from CF's pinned
> module rather than copied into this repository.

`cfenforcement` is exercised through its tests until a mediating component owns the runtime CF
connection. `ioc-proxy-controller` does not depend on CF and uses only the audit persistence boundary.
`TestGetDispositionAgainstConfiguredCF` runs only when `TEST_CF_ENFORCEMENT_ADDRESS` and its
reference identifiers are explicitly supplied; it never starts or mocks CF.

## Test against a configured CF

Run this opt-in integration test only with a real CF endpoint and valid reference identifiers:

```bash
cd backend
TEST_CF_ENFORCEMENT_ADDRESS=cf.example:9003 \
TEST_CF_ENFORCEMENT_MAS_ID='<mas-id>' \
TEST_CF_ENFORCEMENT_SOURCE_AGENT_ID='<source-agent-id>' \
TEST_CF_ENFORCEMENT_DESTINATION_AGENT_ID='<destination-agent-id>' \
TEST_CF_ENFORCEMENT_TRACE_ID='<trace-id>' \
go test -count=1 -run '^TestGetDispositionAgainstConfiguredCF$' -v ./pkg/cfenforcement
```

The test accepts only CF `allow` or `block` responses and verifies the client call is
reference-only. For a local development CF that intentionally serves plaintext gRPC, add
`TEST_CF_ENFORCEMENT_ALLOW_PLAINTEXT=true`; production endpoints use TLS by default. The test
does not start, configure, or simulate CF or its dependencies.

## Packages (from legacy)

| Package | Role |
|---------|------|
| `cfenforcement` | The `ioc.cf.enforcement.v1` gRPC **client** the proxy calls CF with (`Enforcement.GetDisposition`). No CE-author API lives here — a CE author generates against CF's contract, not ours ([ADR 0015](../../docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). |
| `propagator` | `traceparent` propagation helpers for the black-box path; applies no disposition. *Corrected 2026-09-04: read "**eBPF loader**/bindings" until then — the proxy ships **no privileged eBPF loader** ([ADR 0018](../../docs/decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)), so black-box propagation is the **Envoy filter plus the Wasm injector**, and eBPF signal is consumed where a cluster produces it. Tracing as a whole is unscheduled ([ADR 0024](../../docs/decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)), so nothing here is dated.* |
| `l9`, `grpcserver`, `db`, `log`, `cmd` | Shared infrastructure: classification, gRPC server helpers, persistence, logging, CLI plumbing. |
