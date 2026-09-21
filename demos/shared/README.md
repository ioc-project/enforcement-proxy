# Shared local-demo fixtures

- `fake-ce`: deterministic gRPC Cognition Engine fixture registered through real CFN;
  it keeps HTTP health and registration-status endpoints. Its allow/block decision uses the
  destination identity, never message content.
- `bootstrap`: creates/reuses the demo MAS and associates the fixture.
- `slim/server-config.yaml`: node configuration reused separately for ingress and egress.

These standard-library Go programs have no dependency on backend or a local CF
source checkout. They are integration fixtures, not a semantic CE. No common
release verifier is implemented here: demo `verify` commands check service health.
The acceptance requirements are in [ADR 0034](../../docs/decisions/0034-demo-profiles-and-permitted-claims.md).
