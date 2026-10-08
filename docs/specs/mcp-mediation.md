# Spec - Retired MCP relay mediation

[ADR 0039](../decisions/0039-shadi-sender-verifier-replaces-slim-relay.md)
retires native MCP relay enforcement with the central AgentBridge relay.
The Go runtime, exclusive dependencies and interoperability fixtures were removed
on 2026-10-08 after the replacement A2A demos passed real CF/OXP qualification.

## Supported profile

The current [SHADi sender verifier](shadi-verifier.md) governs A2A only.
Financial's local MCP stdio functionality is preserved but is **not governed**.
This does not change Envoy's existing explicit HTTP route semantics.

The previous tools-only JSON-RPC-over-SLIM implementation is available in Git
history before the relay cleanup. It was not MCP-over-SLIMRPC. Its earlier
tests and capabilities must not be attributed to the current sender verifier.

## Enforcement and evidence

There is no MCP authorization decision or MCP enforcement audit claim in the
replacement. Demo MCP results may contribute to an agent's answer without
appearing as governed calls. The [current qualification](../../demos/shared/README.md)
covers configured A2A sends only.

## Limits and identity

This anchor is preserved for historical references. Previous native MCP checks
bound messages to configured SLIM principals using distinct shared credentials.
Those checks did not prove universal non-bypassability or production MLS.
Current sender identity binding and its limitations are specified in the
[SHADi contract](shadi-verifier.md#limits-and-verification).

## Verification and reproduction

There is no current native-MCP enforcement target. The retired
`demo-mcp-verify` and native relay image/test commands are not supported.
Use Git history to reproduce the historical pinned implementation; do not
install its dependencies into the current runtime.
