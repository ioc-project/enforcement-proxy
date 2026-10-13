# Spec - Retired MCP relay mediation

[ADR 0041](../decisions/0041-shadi-sender-verifier-replaces-slim-relay.md)
retires native MCP relay enforcement with the central AgentBridge relay.
The Go runtime, exclusive dependencies and interoperability fixtures were removed
on 2026-10-08 after the replacement A2A demos passed real CF/OXP qualification.

## Supported profile

The current [SHADi sender verifier](shadi-verifier.md) governs A2A only.
Financial's local MCP stdio functionality is preserved but is **not governed**.
The NOA Envoy profile mediates six configured MCP call/control paths as part of
its 16 MAS HTTP routes. See [NOA coverage](../../demos/docker-compose/noa/README.md).
That HTTP route enforcement does not restore the retired native MCP/SLIM relay.

The previous tools-only JSON-RPC-over-SLIM implementation is available in Git
history before the relay cleanup. It was not MCP-over-SLIMRPC. Its earlier
tests and capabilities must not be attributed to the current sender verifier.

## Enforcement and evidence

There is no MCP authorization decision or MCP enforcement audit claim in the
SHADi replacement. Its MCP results may contribute to an agent's answer without
appearing as governed calls. SHADi qualification covers configured A2A sends;
NOA Envoy qualification also checks configured MCP/LLM HTTP calls.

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
