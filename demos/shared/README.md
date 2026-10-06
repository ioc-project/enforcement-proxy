# Shared local-demo fixtures

- `fake-ce`: deterministic gRPC Cognition Engine fixture registered through real CFN;
  it keeps HTTP health and registration-status endpoints. Its allow/block decision uses the
  an explicitly armed trace ID, never message content.
- `bootstrap`: creates/reuses the demo MAS and associates the fixture.
- `slim/server-config.yaml`: shared node configuration for demo SLIM participants.

The fixture consumes the same published CFN module as the backend and logs both
`trace_id` and `span_id` received through CE `EvaluateRequest` (span field 18).
Its gRPC test checks span delivery; it does not establish OXP evidence availability.
Heartbeat runs every second, below the deployment's three-second CE offline threshold.

These standard-library Go programs have no dependency on backend or a local CF
source checkout. They are integration fixtures, not a semantic CE. No common
release verifier is implemented here: demo `verify` commands check service health.
The acceptance requirements are in [ADR 0034](../../docs/decisions/0034-demo-profiles-and-permitted-claims.md).
