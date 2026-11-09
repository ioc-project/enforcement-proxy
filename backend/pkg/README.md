# backend/pkg/

Shared Go infrastructure and the CF client. The client currently returns internal audit-domain
types, so its pkg location is not a guarantee of an independently supported external SDK.

> **Status:** `cfenforcement` and `db` are implemented. CF stubs are consumed from CF's pinned
> module rather than copied into this repository.

Envoy and the SHADi verifier own `cfenforcement` decision connections through the shared core.
The mediation-core selects audit destinations and owns the internal debug writer; it does not call
`GetDisposition`. The same CF connection/timeout lifecycle implements `AppendAuditRecord`, using
CF-owned generated types and validation from the pinned module. Only a matching committed receipt
completes delivery; the existing adapter journal owns retries. No CF proto or ingestion storage
implementation is copied here. Local database/Explorer remain debug tools; see
[audit settings](../../docs/specs/audit-persistence-settings.md).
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
TEST_CF_ENFORCEMENT_SPAN_ID='<span-id>' \
go test -count=1 -run '^TestGetDispositionAgainstConfiguredCF$' -v ./pkg/cfenforcement
```

The test accepts only CF `allow` or `block` responses and verifies the client call is
reference-only. For a local development CF that intentionally serves plaintext gRPC, add
`TEST_CF_ENFORCEMENT_ALLOW_PLAINTEXT=true`; production endpoints use TLS by default. The test
does not start, configure, or simulate CF or its dependencies.

## Implemented packages

| Package | Role |
|---|---|
| `cfenforcement` | CF client, registered keys and required/value validation before RPC |
| `db` | Mediation-core persistence helpers |

There is no current propagator, L9 parser or CE-author API here. CEs integrate with CF's contracts.
The shared mediation core preserves registered metadata. HTTP certificate/cluster binding and
host certificate/route binding live in their adapters; see the [backend layout](../README.md).
Local test evidence does not replace production CF/CE or deployment qualification.
